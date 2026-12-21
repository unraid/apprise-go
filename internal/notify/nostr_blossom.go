package notify

import (
	"bytes"
	"cmp"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"fiatjaf.com/nostr"
)

type nostrBlob struct {
	URL, MIME, Digest, Original, Key, Nonce string
	Size                                    int
}

func (target *nostrTarget) uploadAll(attachments []Attachment, encrypted bool) ([]nostrBlob, error) {
	var blobs []nostrBlob
	for index, attachment := range attachments {
		key := fmt.Sprintf("blob/%d", index)
		var blob nostrBlob
		if stored := target.recall(key); stored != "" && json.Unmarshal([]byte(stored), &blob) == nil {
			blobs = append(blobs, blob)
			continue
		}
		data := attachment.Data
		mediaType := cmp.Or(attachment.MIMEType, "application/octet-stream")
		blob.MIME = mediaType
		if encrypted {
			var err error
			data, blob.Key, blob.Nonce, err = encryptNostrFile(data)
			if err != nil {
				return nil, err
			}
			blob.Original = fmt.Sprintf("%x", sha256.Sum256(attachment.Data))
			mediaType = "application/octet-stream"
		}
		blob.Digest = fmt.Sprintf("%x", sha256.Sum256(data))
		blob.Size = len(data)
		link, err := target.uploadBlob(data, mediaType, blob.Digest)
		if err != nil {
			return nil, err
		}
		blob.URL = link
		blobs = append(blobs, blob)
		if encoded, err := json.Marshal(blob); err == nil {
			target.remember(key, string(encoded))
		}
	}
	return blobs, nil
}

func encryptNostrFile(data []byte) ([]byte, string, string, error) {
	key := make([]byte, 32)
	nonce := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return nil, "", "", err
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, "", "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, "", "", err
	}
	// NIP-17 file recipients expect a 16 byte nonce in the sealed event.
	ciphertext, err := cipher.NewGCMWithNonceSize(block, len(nonce))
	if err != nil {
		return nil, "", "", err
	}
	return ciphertext.Seal(nil, nonce, data, nil), hex.EncodeToString(key), hex.EncodeToString(nonce), nil
}

func (target *nostrTarget) blossomEndpoint() (string, bool) {
	if target.blossom != "" {
		return target.blossom, false
	}
	const defaultServer = "https://nostr.download"
	var server string
	if storeGetJSON(target.store, "blossom", &server) && server != "" {
		return server, true
	}
	servers, err := target.lookupTags(10063, target.public, "server")
	if err != nil {
		return defaultServer, true
	}
	server = defaultServer
	for _, value := range servers {
		endpoint, err := nostrEndpoint(value, "https")
		if err == nil && endpoint.RawQuery == "" {
			server = strings.TrimRight(endpoint.String(), "/")
			break
		}
	}
	_ = target.store.Set("blossom", server, nostrStoreTTL)
	return server, true
}

func (target *nostrTarget) uploadBlob(data []byte, mediaType, digest string) (string, error) {
	server, publicOnly := target.blossomEndpoint()
	auth, err := target.sign(24242, "Upload Blob", nostr.Tags{{"t", "upload"}, {"x", digest}, {"expiration", fmt.Sprint(fixedTime().Add(5 * time.Minute).Unix())}})
	if err != nil {
		return "", err
	}
	ctx, cancel := target.networkContext()
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, server+"/upload", bytes.NewReader(data))
	if err != nil {
		return "", withoutPushURL(err)
	}
	request.Header.Set("User-Agent", "Apprise")
	request.Header.Set("Content-Type", mediaType)
	request.Header.Set("X-SHA-256", digest)
	request.Header.Set("Authorization", "Nostr "+base64.RawURLEncoding.EncodeToString([]byte(auth.String())))
	response, err := target.networkClient(publicOnly, target.redirect).Do(request)
	if err != nil {
		return "", fmt.Errorf("failed to upload Nostr Blossom attachment")
	}
	defer response.Body.Close()
	if err = requirePushStatus(response, http.StatusOK, http.StatusCreated); err != nil {
		return "", err
	}
	var result struct {
		URL    string `json:"url"`
		Digest string `json:"sha256"`
		Size   *int   `json:"size"`
	}
	if err = decodeNostrBody(response, &result); err != nil {
		return "", err
	}
	link, err := nostrEndpoint(result.URL, "http", "https")
	if err != nil || (strings.HasPrefix(server, "https://") && link.Scheme != "https") ||
		!strings.EqualFold(result.Digest, digest) || (result.Size != nil && *result.Size != len(data)) {
		return "", fmt.Errorf("inconsistent attachment details from Nostr Blossom server")
	}
	return link.String(), nil
}

func decodeNostrBody(response *http.Response, result any) error {
	data, err := io.ReadAll(io.LimitReader(response.Body, nostrResponseLimit+1))
	if err != nil || len(data) > nostrResponseLimit {
		return fmt.Errorf("could not read Nostr response within its size limit")
	}
	if err = json.Unmarshal(data, result); err != nil {
		return fmt.Errorf("invalid Nostr JSON response")
	}
	return nil
}
