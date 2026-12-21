package notify

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"fiatjaf.com/nostr"
	"fiatjaf.com/nostr/nip04"
	"fiatjaf.com/nostr/nip19"
	"fiatjaf.com/nostr/nip44"
	"github.com/decred/dcrd/dcrec/secp256k1/v4"
)

const nostrStoreTTL = 6 * time.Hour

var nostrNIP05 = regexp.MustCompile(`(?i)^[a-z0-9._-]+@[a-z0-9-]+(\.[a-z0-9-]+)+$`)

type nostrTarget struct {
	deliveryTracker
	secret                      nostr.SecretKey
	public                      nostr.PubKey
	targets, relays             []string
	hasInvalidTargets           bool
	mode, blossom               string
	verify, redirect            bool
	connectTimeout, readTimeout time.Duration
	store                       Store
}

func NewNostrTarget(parsed *ParsedURL) (Sender, error) {
	value := strings.TrimSpace(cmp.Or(parsed.Query["key"], parsed.Host))
	var secret nostr.SecretKey
	if len(value) == 64 {
		secret, _ = nostr.SecretKeyFromHex(value)
	} else if strings.HasPrefix(strings.ToLower(value), "nsec1") {
		if prefix, decoded, err := nip19.Decode(value); err == nil && prefix == "nsec" {
			secret, _ = decoded.(nostr.SecretKey)
		}
	}
	var scalar secp256k1.ModNScalar
	if scalar.SetByteSlice(secret[:]) || scalar.IsZero() {
		return nil, fmt.Errorf("invalid Nostr secret key")
	}
	mode := strings.ToLower(strings.TrimSpace(cmp.Or(parsed.Query["mode"], "nip17")))
	if mode != "nip17" && mode != "nip04" {
		return nil, fmt.Errorf("invalid Nostr delivery mode")
	}
	target := &nostrTarget{
		secret: secret, public: secret.Public(), mode: mode,
		verify:         parseBoolWithDefault(parsed.Query["verify"], true),
		redirect:       parseBoolWithDefault(parsed.Query["redirect"], true),
		connectTimeout: defaultConnectTimeout, readTimeout: defaultReadTimeout,
	}
	for _, relay := range nostrList(parsed.Query["relay"]) {
		if !strings.Contains(relay, "://") {
			relay = "wss://" + relay
		}
		endpoint, err := nostrEndpoint(relay, "ws", "wss")
		if err != nil || endpoint.RawQuery != "" {
			return nil, fmt.Errorf("invalid Nostr relay")
		}
		target.relays = append(target.relays, endpoint.String())
	}
	if len(target.relays) == 0 {
		target.relays = []string{"wss://relay.damus.io", "wss://nos.lol", "wss://relay.primal.net"}
	}
	if blossom := strings.TrimSpace(parsed.Query["blossom"]); blossom != "" {
		if !strings.Contains(blossom, "://") {
			blossom = "https://" + blossom
		}
		endpoint, err := nostrEndpoint(blossom, "http", "https")
		if err != nil || endpoint.RawQuery != "" {
			return nil, fmt.Errorf("invalid Nostr Blossom server")
		}
		target.blossom = strings.TrimRight(endpoint.String(), "/")
	}
	for _, value := range append(splitPath(parsed.Path), nostrList(parsed.Query["to"])...) {
		if key, ok := nostrRecipientKey(value); ok {
			target.targets = append(target.targets, key.Hex())
		} else if nostrNIP05.MatchString(value) {
			target.targets = append(target.targets, strings.ToLower(value))
		} else {
			target.hasInvalidTargets = true
		}
	}
	// Keep discovered lists scoped to the sender, including ?key= URLs.
	storeURL := *parsed
	storeURL.User, storeURL.HasUser = target.public.Hex(), true
	storeURL.Host = target.public.Hex()
	storeURL.Path = ""
	target.store = StoreFor(&storeURL)
	return target, nil
}

func nostrList(value string) []string {
	return strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune(" \t\r\n,;|", r) })
}

func nostrRecipientKey(value string) (nostr.PubKey, bool) {
	if prefix, decoded, err := nip19.Decode(value); err == nil && prefix == "npub" {
		key, ok := decoded.(nostr.PubKey)
		if !ok {
			return nostr.PubKey{}, false
		}
		value = key.Hex()
	}
	key, err := nostr.PubKeyFromHex(value)
	return key, err == nil
}

func (target *nostrTarget) Send(body, title string, notifyType NotifyType) error {
	return target.SendWithAttachments(body, title, notifyType, nil)
}

func (target *nostrTarget) SendWithAttachments(body, title string, _ NotifyType, attachments []Attachment) error {
	body = mergeTitleBody(title, body)
	currentHTTPOptionsMu.RLock()
	target.connectTimeout = currentHTTPOptions.connectTimeout
	target.readTimeout = currentHTTPOptions.readTimeout
	currentHTTPOptionsMu.RUnlock()
	if len(target.targets) == 0 && target.hasInvalidTargets {
		return fmt.Errorf("no valid Nostr recipients")
	}

	privateFiles := len(target.targets) > 0 && target.mode == "nip17"
	blobs, err := target.uploadAll(attachments, privateFiles)
	if err != nil {
		return err
	}
	if len(target.targets) == 0 {
		events, err := target.cachedEvents("note", func() ([]nostr.Event, error) {
			var tags nostr.Tags
			content := body
			for _, blob := range blobs {
				content = joinNostrBody(content, blob.URL)
				tags = append(tags, nostr.Tag{"imeta", "url " + blob.URL, "m " + blob.MIME, "x " + blob.Digest, fmt.Sprintf("size %d", blob.Size)})
			}
			note, err := target.sign(1, content, tags)
			return []nostr.Event{note}, err
		})
		if err != nil {
			return err
		}
		return target.publish(target.relays, events, false)
	}
	var outcome sendOutcome
	for _, address := range target.targets {
		if target.isDelivered(address) {
			continue
		}
		recipient, err := target.resolve(address)
		if err == nil {
			if target.mode == "nip04" {
				err = target.sendNIP04(recipient, body, blobs)
			} else {
				err = target.sendNIP17(recipient, body, blobs)
			}
		}
		outcome.record(err)
		if err == nil {
			target.markDelivered(address)
		}
	}
	return outcome.err()
}

func joinNostrBody(body, link string) string {
	if body == "" {
		return link
	}
	return body + "\n" + link
}

func (target *nostrTarget) sendNIP04(recipient nostr.PubKey, body string, blobs []nostrBlob) error {
	events, err := target.cachedEvents("nip04/"+recipient.Hex(), func() ([]nostr.Event, error) {
		for _, blob := range blobs {
			body = joinNostrBody(body, blob.URL)
		}
		key, err := nip04.ComputeSharedSecret(recipient, target.secret)
		if err != nil {
			return nil, err
		}
		encrypted, err := nip04.Encrypt(body, key)
		if err != nil {
			return nil, err
		}
		event, err := target.sign(4, encrypted, nostr.Tags{{"p", recipient.Hex()}})
		return []nostr.Event{event}, err
	})
	if err != nil {
		return err
	}
	return target.publish(target.relays, events, false)
}

func (target *nostrTarget) sendNIP17(recipient nostr.PubKey, body string, blobs []nostrBlob) error {
	relays, err := target.inboxRelays(recipient)
	if err != nil {
		return err
	}
	if len(relays) == 0 {
		return fmt.Errorf("Nostr recipient has not published any NIP-17 inbox relays")
	}
	rumors := target.rumors(recipient, body, blobs)
	events, err := target.cachedEvents("nip17/"+recipient.Hex(), func() ([]nostr.Event, error) {
		return target.wrapEvents(recipient, rumors)
	})
	if err != nil {
		return err
	}
	if err = target.publish(relays, events, recipient != target.public); err != nil {
		return err
	}
	if recipient != target.public {
		if ownRelays, err := target.inboxRelays(target.public); err == nil && len(ownRelays) > 0 {
			if ownEvents, err := target.wrapEvents(target.public, rumors); err == nil {
				_ = target.publish(ownRelays, ownEvents, false)
			}
		}
	}
	return nil
}

func (target *nostrTarget) rumors(recipient nostr.PubKey, body string, blobs []nostrBlob) []nostr.Event {
	now := nostr.Timestamp(fixedTime().Unix())
	var messages []nostr.Event
	if body != "" {
		messages = append(messages, nostr.Event{Kind: 14, PubKey: target.public, CreatedAt: now, Content: body, Tags: nostr.Tags{{"p", recipient.Hex()}}})
	}
	for _, blob := range blobs {
		messages = append(messages, nostr.Event{Kind: 15, PubKey: target.public, CreatedAt: now, Content: blob.URL, Tags: nostr.Tags{
			{"p", recipient.Hex()}, {"file-type", blob.MIME}, {"encryption-algorithm", "aes-gcm"},
			{"decryption-key", blob.Key}, {"decryption-nonce", blob.Nonce}, {"x", blob.Digest}, {"ox", blob.Original}, {"size", fmt.Sprint(blob.Size)},
		}})
	}
	return messages
}

func (target *nostrTarget) wrapEvents(recipient nostr.PubKey, rumors []nostr.Event) ([]nostr.Event, error) {
	events := make([]nostr.Event, 0, len(rumors))
	for _, message := range rumors {
		message.SetID()
		rumor, err := json.Marshal(map[string]any{
			"pubkey": message.PubKey.Hex(), "created_at": message.CreatedAt, "kind": message.Kind,
			"tags": message.Tags, "content": message.Content, "id": message.ID.Hex(),
		})
		if err != nil {
			return nil, err
		}
		seal, err := nostrWrap(13, string(rumor), target.secret, recipient, nil)
		if err != nil {
			return nil, err
		}
		wrapper, err := nostrWrap(1059, seal.String(), nostr.Generate(), recipient, nostr.Tags{{"p", recipient.Hex()}})
		if err != nil {
			return nil, err
		}
		events = append(events, wrapper)
	}
	return events, nil
}

func nostrWrap(kind nostr.Kind, content string, key nostr.SecretKey, recipient nostr.PubKey, tags nostr.Tags) (nostr.Event, error) {
	conversation, err := nip44.GenerateConversationKey(recipient, key)
	if err != nil {
		return nostr.Event{}, err
	}
	encrypted, err := nip44.Encrypt(content, conversation)
	if err != nil {
		return nostr.Event{}, err
	}
	jitter, err := rand.Int(rand.Reader, big.NewInt(2*24*60*60))
	if err != nil {
		return nostr.Event{}, err
	}
	if tags == nil {
		tags = nostr.Tags{}
	}
	event := nostr.Event{Kind: kind, Content: encrypted, CreatedAt: nostr.Timestamp(fixedTime().Unix() - jitter.Int64()), Tags: tags}
	err = event.Sign(key)
	return event, err
}

func (target *nostrTarget) sign(kind nostr.Kind, content string, tags nostr.Tags) (nostr.Event, error) {
	if tags == nil {
		tags = nostr.Tags{}
	}
	event := nostr.Event{Kind: kind, Content: content, CreatedAt: nostr.Timestamp(fixedTime().Unix()), Tags: tags}
	err := event.Sign(target.secret)
	return event, err
}

func (target *nostrTarget) cachedEvents(key string, create func() ([]nostr.Event, error)) ([]nostr.Event, error) {
	var events []nostr.Event
	if cached := target.recall(key); cached != "" && json.Unmarshal([]byte(cached), &events) == nil {
		return events, nil
	}
	events, err := create()
	if err == nil {
		if encoded, err := json.Marshal(events); err == nil {
			target.remember(key, string(encoded))
		}
	}
	return events, err
}

func (target *nostrTarget) publish(relays []string, events []nostr.Event, publicOnly bool) error {
	if len(events) == 0 {
		return nil
	}
	accepted := make(map[nostr.ID]bool)
	for _, relay := range relays {
		ctx, cancel := target.networkContext()
		connection, err := target.connectRelay(ctx, relay, publicOnly)
		if err == nil {
			for _, event := range events {
				if connection.publish(ctx, event) {
					accepted[event.ID] = true
				}
			}
			_ = connection.ws.CloseNow()
		}
		cancel()
	}
	if len(accepted) != len(events) {
		return fmt.Errorf("Nostr relays accepted %d of %d events", len(accepted), len(events))
	}
	return nil
}

func (target *nostrTarget) lookupTags(kind nostr.Kind, author nostr.PubKey, name string) ([]string, error) {
	var newest *nostr.Event
	answered := false
	for _, relay := range target.relays {
		ctx, cancel := target.networkContext()
		connection, err := target.connectRelay(ctx, relay, false)
		if err == nil {
			event, err := connection.query(ctx, newUUIDv4(), kind, author)
			if err == nil {
				answered = true
				if event != nil && (newest == nil || newest.CreatedAt < event.CreatedAt) {
					newest = event
				}
			}
			_ = connection.ws.CloseNow()
		}
		cancel()
	}
	if !answered {
		return nil, fmt.Errorf("could not query any configured Nostr relay")
	}
	tags := []string{}
	if newest != nil {
		for _, tag := range newest.Tags {
			if len(tag) > 1 && tag[0] == name {
				tags = append(tags, tag[1])
			}
		}
	}
	return tags, nil
}

func (target *nostrTarget) inboxRelays(recipient nostr.PubKey) ([]string, error) {
	key := "inbox/" + recipient.Hex()
	var relays []string
	if storeGetJSON(target.store, key, &relays) {
		return relays, nil
	}
	entries, err := target.lookupTags(10050, recipient, "relay")
	if err != nil {
		return nil, err
	}
	for _, value := range entries {
		endpoint, err := nostrEndpoint(value, "wss")
		if err != nil || endpoint.RawQuery != "" {
			continue
		}
		if relay := endpoint.String(); !slices.Contains(relays, relay) {
			relays = append(relays, relay)
			if len(relays) >= 3 {
				break
			}
		}
	}
	_ = target.store.Set(key, relays, nostrStoreTTL)
	return relays, nil
}

func (target *nostrTarget) resolve(address string) (nostr.PubKey, error) {
	if key, ok := nostrRecipientKey(address); ok {
		return key, nil
	}
	name, domain, ok := strings.Cut(address, "@")
	if !ok {
		return nostr.PubKey{}, fmt.Errorf("invalid Nostr recipient")
	}
	cacheKey := "nip05/" + address
	var stored string
	if storeGetJSON(target.store, cacheKey, &stored) {
		if key, ok := nostrRecipientKey(stored); ok {
			return key, nil
		}
	}
	query := url.Values{"name": {name}}
	endpoint := url.URL{Scheme: "https", Host: domain, Path: "/.well-known/nostr.json", RawQuery: query.Encode()}
	ctx, cancel := target.networkContext()
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nostr.PubKey{}, err
	}
	request.Header.Set("User-Agent", "Apprise")
	request.Header.Set("Accept", "application/json")
	response, err := target.networkClient(true, false).Do(request)
	if err != nil {
		return nostr.PubKey{}, fmt.Errorf("Nostr address lookup failed")
	}
	defer response.Body.Close()
	if err = requirePushStatus(response, http.StatusOK); err != nil {
		return nostr.PubKey{}, err
	}
	var result struct {
		Names map[string]string `json:"names"`
	}
	if err = decodeNostrBody(response, &result); err != nil {
		return nostr.PubKey{}, err
	}
	key, err := nostr.PubKeyFromHex(result.Names[name])
	if err != nil {
		return nostr.PubKey{}, fmt.Errorf("Nostr address did not provide a valid public key")
	}
	_ = target.store.Set(cacheKey, key.Hex(), nostrStoreTTL)
	return key, nil
}
