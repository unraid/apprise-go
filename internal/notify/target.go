package notify

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

type Sender interface {
	Send(body, title string, notifyType NotifyType) error
}

type AttachmentSender interface {
	SendWithAttachments(body, title string, notifyType NotifyType, attachments []Attachment) error
}

var ErrAttachmentsUnsupported = errors.New("attachments unsupported by target")

type buildTargetFunc func(*ParsedURL) (Sender, error)

type UnsupportedSchemaError struct {
	Schema string
}

func (e *UnsupportedSchemaError) Error() string {
	return "unsupported url schema: " + e.Schema
}

func IsUnsupportedSchema(err error) bool {
	var schemaErr *UnsupportedSchemaError
	return errors.As(err, &schemaErr)
}

func NewTarget(parsed *ParsedURL) (Sender, error) {
	if parsed == nil {
		return nil, fmt.Errorf("nil parsed url")
	}
	if _, _, err := retrySettings(parsed); err != nil {
		return nil, err
	}
	builder, ok := targetBuilders[strings.ToLower(parsed.Scheme)]
	if !ok {
		return nil, &UnsupportedSchemaError{Schema: parsed.Scheme}
	}
	if err := applyChoiceArgs(parsed); err != nil {
		return nil, err
	}
	if err := applyIntArgs(parsed); err != nil {
		return nil, err
	}
	if err := applyTokenFormats(parsed); err != nil {
		return nil, err
	}
	if err := applyHostRequirements(parsed); err != nil {
		return nil, err
	}
	if err := applyArgRules(parsed); err != nil {
		return nil, err
	}
	return builder(parsed)
}

func SendTargetURL(rawURL, body, title, inputFormat string, notifyType NotifyType) error {
	return SendTargetURLWithAttachments(rawURL, body, title, inputFormat, notifyType, nil)
}

func SendTargetURLWithAttachments(rawURL, body, title, inputFormat string, notifyType NotifyType, attachments []Attachment) error {
	parsed, err := ParseURL(rawURL)
	if err != nil {
		return err
	}

	sendBody, err := ConvertMessageFormatForTarget(parsed, body, inputFormat)
	if err != nil {
		return err
	}

	target, err := NewTarget(parsed)
	if err != nil {
		return err
	}
	return DispatchSendWithInput(
		target, parsed, sendBody, title, inputFormat, notifyType, attachments)
}

// DispatchSendWithOverflow applies the service's overflow rules before
// sending, which is what upstream's base class does ahead of every send.
//
// A body longer than the service accepts becomes several notifications under
// ?overflow=split, or a shortened one under ?overflow=truncate. The default is
// upstream — leave the content alone — so a caller who has not asked for
// either gets exactly what they always did.
func DispatchSendWithOverflow(
	target Sender,
	parsed *ParsedURL,
	body, title string,
	notifyType NotifyType,
	attachments []Attachment,
) error {
	return DispatchSendWithInput(target, parsed, body, title, "", notifyType, attachments)
}

// DispatchSendWithInput is DispatchSendWithOverflow with the format the caller
// declared the body was in, which decides how a folded title is rendered.
func DispatchSendWithInput(
	target Sender,
	parsed *ParsedURL,
	body, title, inputFormat string,
	notifyType NotifyType,
	attachments []Attachment,
) error {
	mode := ""
	format := ""
	emojis := false
	if parsed != nil {
		parsed.sourceNotifyFormat = normalizeNotifyFormat(inputFormat)
		mode = parsed.Query["overflow"]
		format = targetNotifyFormat(parsed)
		emojis = parseBoolWithDefault(parsed.Query["emojis"], false)
	}

	// Codes are swapped before anything is measured, so a body that only
	// overflows once its emoji are expanded splits the same way upstream's
	// does.
	if emojis {
		body = ApplyEmojis(body)
		title = ApplyEmojis(title)
	}

	if parsed != nil && inputFormat != "" {
		limits, _ := overflowLimitsFor(parsed.Scheme)
		if resolved, ok := dynamicOverflowLimits(parsed.Scheme, parsed, limits); ok {
			limits = resolved
		}
		if limits.titleMax <= 0 && title != "" {
			var err error
			title, err = ConvertMessageFormat(title, inputFormat, format)
			if err != nil {
				return err
			}
		}
	}
	// The transport settings for this send: how long to wait for a
	// connection and for a reply, and whether to follow redirects.
	options := defaultHTTPOptions()
	options.deadline = time.Now().Add(60 * time.Second)
	if parsed != nil && parsed.deadlineConfigured {
		options.deadline = parsed.notificationDeadline
	}
	if parsed != nil {
		if seconds, err := strconv.ParseFloat(strings.TrimSpace(parsed.Query["cto"]), 64); err == nil && seconds > 0 && !math.IsInf(seconds, 0) && !math.IsNaN(seconds) {
			options.connectTimeout = time.Duration(seconds * float64(time.Second))
		}
		if seconds, err := strconv.ParseFloat(strings.TrimSpace(parsed.Query["rto"]), 64); err == nil && seconds > 0 && !math.IsInf(seconds, 0) && !math.IsNaN(seconds) {
			options.readTimeout = time.Duration(seconds * float64(time.Second))
		}
		options.followRedirect = parseBoolWithDefault(parsed.Query["redirect"], true)
	}
	defer withHTTPOptions(options)()

	optional := false
	if parsed != nil {
		optional = parseBoolWithDefault(parsed.Query["optional"], false)
	}

	retries, wait, settingsError := retrySettings(parsed)
	if settingsError != nil {
		return settingsError
	}

	parts := ApplyOverflowForURLWithInput(parsed, mode, format, inputFormat, title, body)
	previousDialect := false
	if parsed != nil {
		previousDialect = parsed.dialectApplied
		defer func() { parsed.dialectApplied = previousDialect }()
	}
	parts = applyDialectOverflow(parsed, mode, format, inputFormat, parts)
	lifecycle, tracksDelivery := target.(notificationLifecycle)
	if tracksDelivery {
		lifecycle.beginNotification(retries > 0)
		defer lifecycle.beginNotification(false)
	}

	// One attempt covers all pieces. A later attempt revisits only pieces
	// that failed, and each provider preserves accepted targets within them.
	accepted := map[int]bool{}
	var final error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 && wait > 0 {
			pause := wait
			if !options.deadline.IsZero() {
				remaining := time.Until(options.deadline)
				if remaining < 0 {
					remaining = 0
				}
				if remaining < pause {
					pause = remaining
				}
			}
			time.Sleep(pause)
		}
		if !options.deadline.IsZero() && !time.Now().Before(options.deadline) {
			final = context.DeadlineExceeded
			break
		}
		var outcome sendOutcome
		for index, part := range parts {
			if accepted[index] {
				continue
			}
			if !options.deadline.IsZero() && !time.Now().Before(options.deadline) {
				outcome.record(context.DeadlineExceeded)
				break
			}
			if tracksDelivery {
				lifecycle.beginPiece(index)
			}
			carried := attachments
			attachIndex := 0
			if parsed != nil && isTelegramScheme(parsed.Scheme) && telegramContentPlacement(parsed.Query["content"]) == "before" {
				attachIndex = len(parts) - 1
			}
			if index != attachIndex {
				carried = nil
			}
			if mode == OverflowTruncate && len(carried) > 1 {
				carried = carried[:1]
			}
			err := DispatchSend(target, part.Body, part.Title, notifyType, carried)
			if err == nil {
				accepted[index] = true
			}
			outcome.record(err)
		}
		final = outcome.err()
		if final == nil {
			break
		}
	}
	if optional {
		return nil
	}
	return final
}

func DispatchSend(target Sender, body, title string, notifyType NotifyType, attachments []Attachment) error {
	if len(attachments) == 0 {
		return target.Send(body, title, notifyType)
	}
	sender, ok := target.(AttachmentSender)
	if !ok {
		return ErrAttachmentsUnsupported
	}
	return sender.SendWithAttachments(body, title, notifyType, attachments)
}

func TargetSchemaName(schema string) string {
	switch strings.ToLower(schema) {
	case "apprises":
		return "apprise"
	case "barks":
		return "bark"
	case "wxteams":
		return "wxteams"
	case "victorops":
		return "splunk"
	case "workflows":
		return "workflow"
	case "elks":
		return "46elks"
	case "nexmo":
		return "vonage"
	case "smseagles":
		return "smseagle"
	case "smsmgr":
		return "smsmanager"
	case "signals":
		return "signal"
	case "rockets":
		return "rocket"
	case "mmosts":
		return "mmost"
	case "nctalks":
		return "nctalk"
	case "psafers":
		return "psafer"
	case "lametrics":
		return "lametric"
	case "nclouds":
		return "ncloud"
	case "mastodons", "toot", "toots":
		return "mastodon"
	case "misskeys":
		return "misskey"
	case "bsky":
		return "bluesky"
	case "tweet", "x":
		return "twitter"
	case "matrixs":
		return "matrix"
	case "jsons":
		return "json"
	case "forms":
		return "form"
	case "gotifys":
		return "gotify"
	case "pushdeers":
		return "pushdeer"
	case "pjet", "pjets":
		return "pushjet"
	case "pbul":
		return "pushbullet"
	case "pover":
		return "pushover"
	case "noticas":
		return "notica"
	case "mailtos":
		return "mailto"
	case "amqps":
		return "amqp"
	case "deltachats":
		return "deltachat"
	case "goalerts":
		return "goalert"
	case "gorushs":
		return "gorush"
	case "onebots":
		return "onebot"
	case "zcliq", "zohocliq":
		return "cliq"
	case "simplepush":
		return "spush"
	case "mobilemsg":
		return "mobilemessage"
	case "mqtts":
		return "mqtt"
	case "smpps":
		return "smpp"
	case "azure", "o365":
		return "office365"
	case "enigma2s":
		return "enigma2"
	case "embys":
		return "emby"
	case "xbmcs", "kodi", "kodis":
		return "xbmc"
	case "hassios":
		return "hassio"
	case "parseps":
		return "parsep"
	case "synologys":
		return "synology"
	default:
		return strings.ToLower(schema)
	}
}

var targetBuilders = map[string]buildTargetFunc{
	"nostr":         NewNostrTarget,
	"vikunjas":      NewVikunjaTarget,
	"vikunja":       NewVikunjaTarget,
	"vk":            NewVKTarget,
	"stoats":        NewRevoltSender,
	"stoat":         NewRevoltSender,
	"revolts":       NewRevoltSender,
	"whapi":         NewWhapiTarget,
	"wahas":         NewWAHATarget,
	"waha":          NewWAHATarget,
	"max":           NewMAXTarget,
	"wirepusher":    NewWirePusherTarget,
	"taskade":       NewTaskadeTarget,
	"bale":          NewBaleTarget,
	"opush":         NewOpushTarget,
	"notifyapp":     NewNotifyAppTarget,
	"anypush":       NewAnypushTarget,
	"awswhatsapp":   func(p *ParsedURL) (Sender, error) { return NewAWSWhatsAppTarget(p) },
	"sparetexts":    func(p *ParsedURL) (Sender, error) { return NewSparetextTarget(p) },
	"sparetext":     func(p *ParsedURL) (Sender, error) { return NewSparetextTarget(p) },
	"callmebot":     func(p *ParsedURL) (Sender, error) { return NewCallMeBotTarget(p) },
	"acs":           func(p *ParsedURL) (Sender, error) { return NewACSTarget(p) },
	"teltonikas":    func(p *ParsedURL) (Sender, error) { return NewTeltonikaTarget(p) },
	"teltonika":     func(p *ParsedURL) (Sender, error) { return NewTeltonikaTarget(p) },
	"gupshup":       func(p *ParsedURL) (Sender, error) { return NewGupshupTarget(p) },
	"telesign":      func(p *ParsedURL) (Sender, error) { return NewTelesignTarget(p) },
	"smstunnel":     func(p *ParsedURL) (Sender, error) { return NewSMSTunnelTarget(p) },
	"cm":            func(p *ParsedURL) (Sender, error) { return NewCMTarget(p) },
	"textbee":       func(p *ParsedURL) (Sender, error) { return NewTextbeeTarget(p) },
	"klr":           func(p *ParsedURL) (Sender, error) { return NewKaleyraTarget(p) },
	"kaleyra":       func(p *ParsedURL) (Sender, error) { return NewKaleyraTarget(p) },
	"kudosity":      func(p *ParsedURL) (Sender, error) { return NewBurstSMSTarget(p) },
	"nextmsg":       func(p *ParsedURL) (Sender, error) { return NewNextMsgTarget(p) },
	"infobip":       func(p *ParsedURL) (Sender, error) { return NewInfobipTarget(p) },
	"amqp":          func(p *ParsedURL) (Sender, error) { return NewAMQPTarget(p) },
	"amqps":         func(p *ParsedURL) (Sender, error) { return NewAMQPTarget(p) },
	"cliq":          func(p *ParsedURL) (Sender, error) { return NewCliqTarget(p) },
	"zcliq":         func(p *ParsedURL) (Sender, error) { return NewCliqTarget(p) },
	"zohocliq":      func(p *ParsedURL) (Sender, error) { return NewCliqTarget(p) },
	"simplepush":    func(p *ParsedURL) (Sender, error) { return NewSimplePushTarget(p) },
	"github":        func(p *ParsedURL) (Sender, error) { return NewGitHubTarget(p) },
	"deltachat":     func(p *ParsedURL) (Sender, error) { return NewDeltaChatTarget(p) },
	"deltachats":    func(p *ParsedURL) (Sender, error) { return NewDeltaChatTarget(p) },
	"mobilemessage": func(p *ParsedURL) (Sender, error) { return NewMobileMessageTarget(p) },
	"mobilemsg":     func(p *ParsedURL) (Sender, error) { return NewMobileMessageTarget(p) },
	"lfg":           func(p *ParsedURL) (Sender, error) { return NewLFGAlarmTarget(p) },
	"youlmk":        func(p *ParsedURL) (Sender, error) { return NewYouLMKTarget(p) },
	"zalo":          func(p *ParsedURL) (Sender, error) { return NewZaloTarget(p) },
	"onebot":        func(p *ParsedURL) (Sender, error) { return NewOneBotTarget(p) },
	"onebots":       func(p *ParsedURL) (Sender, error) { return NewOneBotTarget(p) },
	"telnyx":        func(p *ParsedURL) (Sender, error) { return NewTelnyxTarget(p) },
	"betterstack":   func(p *ParsedURL) (Sender, error) { return NewBetterStackTarget(p) },
	"goalert":       func(p *ParsedURL) (Sender, error) { return NewGoAlertTarget(p) },
	"goalerts":      func(p *ParsedURL) (Sender, error) { return NewGoAlertTarget(p) },
	"gorush":        func(p *ParsedURL) (Sender, error) { return NewGorushTarget(p) },
	"gorushs":       func(p *ParsedURL) (Sender, error) { return NewGorushTarget(p) },
	"wpush":         func(p *ParsedURL) (Sender, error) { return NewWPushTarget(p) },
	"ilert":         func(p *ParsedURL) (Sender, error) { return NewIncidentServiceTarget(p) },
	"incidentio":    func(p *ParsedURL) (Sender, error) { return NewIncidentServiceTarget(p) },
	"squadcast":     func(p *ParsedURL) (Sender, error) { return NewIncidentServiceTarget(p) },
	"46elks": func(parsed *ParsedURL) (Sender, error) {
		return NewFortySixElksTarget(parsed)
	},
	"apprise": func(parsed *ParsedURL) (Sender, error) {
		return NewAppriseTarget(parsed)
	},
	"apprises": func(parsed *ParsedURL) (Sender, error) {
		return NewAppriseTarget(parsed)
	},
	"aprs": func(parsed *ParsedURL) (Sender, error) {
		return NewAprsTarget(parsed)
	},
	"atalk": func(parsed *ParsedURL) (Sender, error) {
		return NewAfricasTalkingTarget(parsed)
	},
	"azure": func(parsed *ParsedURL) (Sender, error) {
		return NewOffice365Target(parsed)
	},
	"bark": func(parsed *ParsedURL) (Sender, error) {
		return NewBarkTarget(parsed)
	},
	"barks": func(parsed *ParsedURL) (Sender, error) {
		return NewBarkTarget(parsed)
	},
	"bluesky": func(parsed *ParsedURL) (Sender, error) {
		return NewBlueskyTarget(parsed)
	},
	"brevo": func(parsed *ParsedURL) (Sender, error) {
		return NewBrevoTarget(parsed)
	},
	"bsky": func(parsed *ParsedURL) (Sender, error) {
		return NewBlueskyTarget(parsed)
	},
	"bulksms": func(parsed *ParsedURL) (Sender, error) {
		return NewBulkSMSTarget(parsed)
	},
	"bulkvs": func(parsed *ParsedURL) (Sender, error) {
		return NewBulkVSTarget(parsed)
	},
	"burstsms": func(parsed *ParsedURL) (Sender, error) {
		return NewBurstSMSTarget(parsed)
	},
	"chanify": func(parsed *ParsedURL) (Sender, error) {
		return NewChanifyTarget(parsed)
	},
	"clickatell": func(parsed *ParsedURL) (Sender, error) {
		return NewClickatellTarget(parsed)
	},
	"clicksend": func(parsed *ParsedURL) (Sender, error) {
		return NewClickSendTarget(parsed)
	},
	"d7sms": func(parsed *ParsedURL) (Sender, error) {
		return NewD7NetworksTarget(parsed)
	},
	"dapnet": func(parsed *ParsedURL) (Sender, error) {
		return NewDapnetTarget(parsed)
	},
	"dbus": func(parsed *ParsedURL) (Sender, error) {
		return NewLocalNotifyTarget(parsed)
	},
	"dingtalk": func(parsed *ParsedURL) (Sender, error) {
		return NewDingTalkTarget(parsed)
	},
	"discord": func(parsed *ParsedURL) (Sender, error) {
		return NewDiscordTarget(parsed)
	},
	"dot": func(parsed *ParsedURL) (Sender, error) {
		return NewDotTarget(parsed)
	},
	"elks": func(parsed *ParsedURL) (Sender, error) {
		return NewFortySixElksTarget(parsed)
	},
	// Jellyfin kept Emby's endpoints, so it shares the target.
	"jellyfin": func(parsed *ParsedURL) (Sender, error) {
		return NewEmbyTarget(parsed)
	},
	"jellyfins": func(parsed *ParsedURL) (Sender, error) {
		return NewEmbyTarget(parsed)
	},
	"emby": func(parsed *ParsedURL) (Sender, error) {
		return NewEmbyTarget(parsed)
	},
	"embys": func(parsed *ParsedURL) (Sender, error) {
		return NewEmbyTarget(parsed)
	},
	"enigma2": func(parsed *ParsedURL) (Sender, error) {
		return NewEnigma2Target(parsed)
	},
	"enigma2s": func(parsed *ParsedURL) (Sender, error) {
		return NewEnigma2Target(parsed)
	},
	"fcm": func(parsed *ParsedURL) (Sender, error) {
		return NewFCMTarget(parsed)
	},
	"feishu": func(parsed *ParsedURL) (Sender, error) {
		return NewFeishuTarget(parsed)
	},
	"flock": func(parsed *ParsedURL) (Sender, error) {
		return NewFlockTarget(parsed)
	},
	"form": func(parsed *ParsedURL) (Sender, error) {
		return NewFormTarget(parsed)
	},
	"forms": func(parsed *ParsedURL) (Sender, error) {
		return NewFormTarget(parsed)
	},
	"freemobile": func(parsed *ParsedURL) (Sender, error) {
		return NewFreeMobileTarget(parsed)
	},
	"gchat": func(parsed *ParsedURL) (Sender, error) {
		return NewGoogleChatTarget(parsed)
	},
	"gio": func(parsed *ParsedURL) (Sender, error) {
		return NewLocalNotifyTarget(parsed)
	},
	"glib": func(parsed *ParsedURL) (Sender, error) {
		return NewLocalNotifyTarget(parsed)
	},
	"gnome": func(parsed *ParsedURL) (Sender, error) {
		return NewLocalNotifyTarget(parsed)
	},
	"gotify": func(parsed *ParsedURL) (Sender, error) {
		return NewGotifyTarget(parsed)
	},
	"gotifys": func(parsed *ParsedURL) (Sender, error) {
		return NewGotifyTarget(parsed)
	},
	"growl": func(parsed *ParsedURL) (Sender, error) {
		return NewGrowlTarget(parsed)
	},
	"guilded": func(parsed *ParsedURL) (Sender, error) {
		return NewGuildedTarget(parsed)
	},
	"hassio": func(parsed *ParsedURL) (Sender, error) {
		return NewHomeAssistantTarget(parsed)
	},
	"hassios": func(parsed *ParsedURL) (Sender, error) {
		return NewHomeAssistantTarget(parsed)
	},
	"httpsms": func(parsed *ParsedURL) (Sender, error) {
		return NewHttpSMSTarget(parsed)
	},
	"ifttt": func(parsed *ParsedURL) (Sender, error) {
		return NewIFTTTTarget(parsed)
	},
	"join": func(parsed *ParsedURL) (Sender, error) {
		return NewJoinTarget(parsed)
	},
	"json": func(parsed *ParsedURL) (Sender, error) {
		return NewJSONTarget(parsed)
	},
	"jsons": func(parsed *ParsedURL) (Sender, error) {
		return NewJSONTarget(parsed)
	},
	"kavenegar": func(parsed *ParsedURL) (Sender, error) {
		return NewKavenegarTarget(parsed)
	},
	"kde": func(parsed *ParsedURL) (Sender, error) {
		return NewLocalNotifyTarget(parsed)
	},
	"kodi": func(parsed *ParsedURL) (Sender, error) {
		return NewXBMCTarget(parsed)
	},
	"kodis": func(parsed *ParsedURL) (Sender, error) {
		return NewXBMCTarget(parsed)
	},
	"kumulos": func(parsed *ParsedURL) (Sender, error) {
		return NewKumulosTarget(parsed)
	},
	"lametric": func(parsed *ParsedURL) (Sender, error) {
		return NewLametricTarget(parsed)
	},
	"lametrics": func(parsed *ParsedURL) (Sender, error) {
		return NewLametricTarget(parsed)
	},
	"lark": func(parsed *ParsedURL) (Sender, error) {
		return NewLarkTarget(parsed)
	},
	"lauther": func(parsed *ParsedURL) (Sender, error) {
		return NewLautherTarget(parsed)
	},
	"line": func(parsed *ParsedURL) (Sender, error) {
		return NewLineTarget(parsed)
	},
	"macosx": func(parsed *ParsedURL) (Sender, error) {
		return NewMacOSXTarget(parsed)
	},
	"mailgun": func(parsed *ParsedURL) (Sender, error) {
		return NewMailgunTarget(parsed)
	},
	"mailto": func(parsed *ParsedURL) (Sender, error) {
		return NewMailtoTarget(parsed)
	},
	"mailtos": func(parsed *ParsedURL) (Sender, error) {
		return NewMailtoTarget(parsed)
	},
	"mastodon": func(parsed *ParsedURL) (Sender, error) {
		return NewMastodonTarget(parsed)
	},
	"mastodons": func(parsed *ParsedURL) (Sender, error) {
		return NewMastodonTarget(parsed)
	},
	"matrix": func(parsed *ParsedURL) (Sender, error) {
		return NewMatrixTarget(parsed)
	},
	"matrixs": func(parsed *ParsedURL) (Sender, error) {
		return NewMatrixTarget(parsed)
	},
	"misskey": func(parsed *ParsedURL) (Sender, error) {
		return NewMisskeyTarget(parsed)
	},
	"misskeys": func(parsed *ParsedURL) (Sender, error) {
		return NewMisskeyTarget(parsed)
	},
	"mmost": func(parsed *ParsedURL) (Sender, error) {
		return NewMattermostTarget(parsed)
	},
	"mmosts": func(parsed *ParsedURL) (Sender, error) {
		return NewMattermostTarget(parsed)
	},
	"mqtt": func(parsed *ParsedURL) (Sender, error) {
		return NewMQTTTarget(parsed)
	},
	"mqtts": func(parsed *ParsedURL) (Sender, error) {
		return NewMQTTTarget(parsed)
	},
	"msg91": func(parsed *ParsedURL) (Sender, error) {
		return NewMSG91Target(parsed)
	},
	"msgbird": func(parsed *ParsedURL) (Sender, error) {
		return NewMessageBirdTarget(parsed)
	},
	"ncloud": func(parsed *ParsedURL) (Sender, error) {
		return NewNextcloudTarget(parsed)
	},
	"nclouds": func(parsed *ParsedURL) (Sender, error) {
		return NewNextcloudTarget(parsed)
	},
	"nctalk": func(parsed *ParsedURL) (Sender, error) {
		return NewNextcloudTalkTarget(parsed)
	},
	"nctalks": func(parsed *ParsedURL) (Sender, error) {
		return NewNextcloudTalkTarget(parsed)
	},
	"nexmo": func(parsed *ParsedURL) (Sender, error) {
		return NewVonageTarget(parsed)
	},
	"notica": func(parsed *ParsedURL) (Sender, error) {
		return NewNoticaTarget(parsed)
	},
	"noticas": func(parsed *ParsedURL) (Sender, error) {
		return NewNoticaTarget(parsed)
	},
	"notifiarr": func(parsed *ParsedURL) (Sender, error) {
		return NewNotifiarrTarget(parsed)
	},
	"notificos": func(parsed *ParsedURL) (Sender, error) {
		return NewNotificoTarget(parsed)
	},
	"notifico": func(parsed *ParsedURL) (Sender, error) {
		return NewNotificoTarget(parsed)
	},
	"notifly": func(parsed *ParsedURL) (Sender, error) {
		return NewNotiflyTarget(parsed)
	},
	"ntfy": func(parsed *ParsedURL) (Sender, error) {
		return NewNtfyTarget(parsed)
	},
	"ntfys": func(parsed *ParsedURL) (Sender, error) {
		return NewNtfyTarget(parsed)
	},
	"o365": func(parsed *ParsedURL) (Sender, error) {
		return NewOffice365Target(parsed)
	},
	"onesignal": func(parsed *ParsedURL) (Sender, error) {
		return NewOneSignalTarget(parsed)
	},
	"opsgenie": func(parsed *ParsedURL) (Sender, error) {
		return NewOpsgenieTarget(parsed)
	},
	"wechat": func(parsed *ParsedURL) (Sender, error) {
		return NewWeChatTarget(parsed)
	},
	"ringc": func(parsed *ParsedURL) (Sender, error) {
		return NewRingCentralTarget(parsed)
	},
	"session": func(parsed *ParsedURL) (Sender, error) {
		return NewSOGSTarget(parsed)
	},
	"sessions": func(parsed *ParsedURL) (Sender, error) {
		return NewSOGSTarget(parsed)
	},
	"sogs": func(parsed *ParsedURL) (Sender, error) {
		return NewSOGSTarget(parsed)
	},
	"fluxer": func(parsed *ParsedURL) (Sender, error) {
		return NewFluxerTarget(parsed)
	},
	"fluxers": func(parsed *ParsedURL) (Sender, error) {
		return NewFluxerTarget(parsed)
	},
	"irc": func(parsed *ParsedURL) (Sender, error) {
		return NewIRCTarget(parsed)
	},
	"ircs": func(parsed *ParsedURL) (Sender, error) {
		return NewIRCTarget(parsed)
	},
	"xmpp": func(parsed *ParsedURL) (Sender, error) {
		return NewXMPPTarget(parsed)
	},
	"xmpps": func(parsed *ParsedURL) (Sender, error) {
		return NewXMPPTarget(parsed)
	},
	"jira": func(parsed *ParsedURL) (Sender, error) {
		return NewJiraTarget(parsed)
	},
	"pagerduty": func(parsed *ParsedURL) (Sender, error) {
		return NewPagerDutyTarget(parsed)
	},
	"pagertree": func(parsed *ParsedURL) (Sender, error) {
		return NewPagerTreeTarget(parsed)
	},
	"parsep": func(parsed *ParsedURL) (Sender, error) {
		return NewParsePlatformTarget(parsed)
	},
	"parseps": func(parsed *ParsedURL) (Sender, error) {
		return NewParsePlatformTarget(parsed)
	},
	"pbul": func(parsed *ParsedURL) (Sender, error) {
		return NewPushbulletTarget(parsed)
	},
	"pinglet": func(parsed *ParsedURL) (Sender, error) {
		return NewPingletTarget(parsed)
	},
	"pinglets": func(parsed *ParsedURL) (Sender, error) {
		return NewPingletTarget(parsed)
	},
	"pingram": func(parsed *ParsedURL) (Sender, error) {
		return NewPingramTarget(parsed)
	},
	"pjet": func(parsed *ParsedURL) (Sender, error) {
		return NewPushjetTarget(parsed)
	},
	"pjets": func(parsed *ParsedURL) (Sender, error) {
		return NewPushjetTarget(parsed)
	},
	"plivo": func(parsed *ParsedURL) (Sender, error) {
		return NewPlivoTarget(parsed)
	},
	"pover": func(parsed *ParsedURL) (Sender, error) {
		return NewPushoverTarget(parsed)
	},
	"prowl": func(parsed *ParsedURL) (Sender, error) {
		return NewProwlTarget(parsed)
	},
	"psafer": func(parsed *ParsedURL) (Sender, error) {
		return NewPushSaferTarget(parsed)
	},
	"psafers": func(parsed *ParsedURL) (Sender, error) {
		return NewPushSaferTarget(parsed)
	},
	"push": func(parsed *ParsedURL) (Sender, error) {
		return NewTechulusPushTarget(parsed)
	},
	"pushdeer": func(parsed *ParsedURL) (Sender, error) {
		return NewPushDeerTarget(parsed)
	},
	"pushdeers": func(parsed *ParsedURL) (Sender, error) {
		return NewPushDeerTarget(parsed)
	},
	"pushed": func(parsed *ParsedURL) (Sender, error) {
		return NewPushedTarget(parsed)
	},
	"pushme": func(parsed *ParsedURL) (Sender, error) {
		return NewPushMeTarget(parsed)
	},
	// wecom:// is a pushplus alias that pins the channel to WeCom.
	"wecom": func(parsed *ParsedURL) (Sender, error) {
		return NewPushplusTarget(parsed)
	},
	"pushplus": func(parsed *ParsedURL) (Sender, error) {
		return NewPushplusTarget(parsed)
	},
	"pushy": func(parsed *ParsedURL) (Sender, error) {
		return NewPushyTarget(parsed)
	},
	"qq": func(parsed *ParsedURL) (Sender, error) {
		return NewQQTarget(parsed)
	},
	"qt": func(parsed *ParsedURL) (Sender, error) {
		return NewLocalNotifyTarget(parsed)
	},
	"reddit": func(parsed *ParsedURL) (Sender, error) {
		return NewRedditTarget(parsed)
	},
	"resend": func(parsed *ParsedURL) (Sender, error) {
		return NewResendTarget(parsed)
	},
	"revolt": func(parsed *ParsedURL) (Sender, error) {
		return NewRevoltTarget(parsed)
	},
	"rocket": func(parsed *ParsedURL) (Sender, error) {
		return NewRocketChatTarget(parsed)
	},
	"rockets": func(parsed *ParsedURL) (Sender, error) {
		return NewRocketChatTarget(parsed)
	},
	"rsyslog": func(parsed *ParsedURL) (Sender, error) {
		return NewRSyslogTarget(parsed)
	},
	"ryver": func(parsed *ParsedURL) (Sender, error) {
		return NewRyverTarget(parsed)
	},
	"schan": func(parsed *ParsedURL) (Sender, error) {
		return NewServerChanTarget(parsed)
	},
	"sendgrid": func(parsed *ParsedURL) (Sender, error) {
		return NewSendGridTarget(parsed)
	},
	"sendpulse": func(parsed *ParsedURL) (Sender, error) {
		return NewSendPulseTarget(parsed)
	},
	"ses": func(parsed *ParsedURL) (Sender, error) {
		return NewSESTarget(parsed)
	},
	"seven": func(parsed *ParsedURL) (Sender, error) {
		return NewSevenTarget(parsed)
	},
	"sfr": func(parsed *ParsedURL) (Sender, error) {
		return NewSFRTarget(parsed)
	},
	"signal": func(parsed *ParsedURL) (Sender, error) {
		return NewSignalTarget(parsed)
	},
	"signalgrid": func(parsed *ParsedURL) (Sender, error) {
		return NewSignalgridTarget(parsed)
	},
	"signals": func(parsed *ParsedURL) (Sender, error) {
		return NewSignalTarget(parsed)
	},
	"signl4": func(parsed *ParsedURL) (Sender, error) {
		return NewSignl4Target(parsed)
	},
	"sinch": func(parsed *ParsedURL) (Sender, error) {
		return NewSinchTarget(parsed)
	},
	"evolution": func(parsed *ParsedURL) (Sender, error) {
		return NewEvolutionTarget(parsed)
	},
	"evolutions": func(parsed *ParsedURL) (Sender, error) {
		return NewEvolutionTarget(parsed)
	},
	"serwersms": func(parsed *ParsedURL) (Sender, error) {
		return NewSerwerSMSTarget(parsed)
	},
	"octopush": func(parsed *ParsedURL) (Sender, error) {
		return NewOctopushTarget(parsed)
	},
	"eight00com": func(parsed *ParsedURL) (Sender, error) {
		return NewEight00comTarget(parsed)
	},
	"exotel": func(parsed *ParsedURL) (Sender, error) {
		return NewExotelTarget(parsed)
	},
	"smsc": func(parsed *ParsedURL) (Sender, error) {
		return NewSMSCTarget(parsed)
	},
	"notifyre": func(parsed *ParsedURL) (Sender, error) {
		return NewNotifyreTarget(parsed)
	},
	"mailersend": func(parsed *ParsedURL) (Sender, error) {
		return NewMailerSendTarget(parsed)
	},
	"postmark": func(parsed *ParsedURL) (Sender, error) {
		return NewPostmarkTarget(parsed)
	},
	"humhub": func(parsed *ParsedURL) (Sender, error) {
		return NewHumHubTarget(parsed)
	},
	"humhubs": func(parsed *ParsedURL) (Sender, error) {
		return NewHumHubTarget(parsed)
	},
	"pushward": func(parsed *ParsedURL) (Sender, error) {
		return NewPushWardTarget(parsed)
	},
	"groupme": func(parsed *ParsedURL) (Sender, error) {
		return NewGroupMeTarget(parsed)
	},
	"zoom": func(parsed *ParsedURL) (Sender, error) {
		return NewZoomTarget(parsed)
	},
	"viber": func(parsed *ParsedURL) (Sender, error) {
		return NewViberTarget(parsed)
	},
	"flowtriq": func(parsed *ParsedURL) (Sender, error) {
		return NewFlowtriqTarget(parsed)
	},
	"flowtriqs": func(parsed *ParsedURL) (Sender, error) {
		return NewFlowtriqTarget(parsed)
	},
	"kook": func(parsed *ParsedURL) (Sender, error) {
		return NewKookTarget(parsed)
	},
	"stackfield": func(parsed *ParsedURL) (Sender, error) {
		return NewStackfieldTarget(parsed)
	},
	"slack": func(parsed *ParsedURL) (Sender, error) {
		return NewSlackTarget(parsed)
	},
	"smpp": func(parsed *ParsedURL) (Sender, error) {
		return NewSMPPTarget(parsed)
	},
	"smpps": func(parsed *ParsedURL) (Sender, error) {
		return NewSMPPTarget(parsed)
	},
	"smseagle": func(parsed *ParsedURL) (Sender, error) {
		return NewSMSEagleTarget(parsed)
	},
	"smseagles": func(parsed *ParsedURL) (Sender, error) {
		return NewSMSEagleTarget(parsed)
	},
	"smsmanager": func(parsed *ParsedURL) (Sender, error) {
		return NewSMSManagerTarget(parsed)
	},
	"smsmgr": func(parsed *ParsedURL) (Sender, error) {
		return NewSMSManagerTarget(parsed)
	},
	"smtp2go": func(parsed *ParsedURL) (Sender, error) {
		return NewSMTP2GoTarget(parsed)
	},
	"sns": func(parsed *ParsedURL) (Sender, error) {
		return NewSNSTarget(parsed)
	},
	"sparkpost": func(parsed *ParsedURL) (Sender, error) {
		return NewSparkPostTarget(parsed)
	},
	"spike": func(parsed *ParsedURL) (Sender, error) {
		return NewSpikeTarget(parsed)
	},
	"splunk": func(parsed *ParsedURL) (Sender, error) {
		return NewSplunkTarget(parsed)
	},
	"spugpush": func(parsed *ParsedURL) (Sender, error) {
		return NewSpugpushTarget(parsed)
	},
	"spush": func(parsed *ParsedURL) (Sender, error) {
		return NewSimplePushTarget(parsed)
	},
	"strmlabs": func(parsed *ParsedURL) (Sender, error) {
		return NewStreamlabsTarget(parsed)
	},
	"synology": func(parsed *ParsedURL) (Sender, error) {
		return NewSynologyTarget(parsed)
	},
	"synologys": func(parsed *ParsedURL) (Sender, error) {
		return NewSynologyTarget(parsed)
	},
	"syslog": func(parsed *ParsedURL) (Sender, error) {
		return NewSyslogTarget(parsed)
	},
	"callmemcp":   func(parsed *ParsedURL) (Sender, error) { return NewCallMeMCPTarget(parsed) },
	"firehydrant": func(parsed *ParsedURL) (Sender, error) { return NewFireHydrantTarget(parsed) },
	"xmatters":    func(parsed *ParsedURL) (Sender, error) { return NewXMattersTarget(parsed) },
	"instagram":   func(parsed *ParsedURL) (Sender, error) { return NewInstagramTarget(parsed) },
	"opsimate":    func(parsed *ParsedURL) (Sender, error) { return NewOpsiMateTarget(parsed) },
	"opsimates":   func(parsed *ParsedURL) (Sender, error) { return NewOpsiMateTarget(parsed) },
	"ipp":         func(parsed *ParsedURL) (Sender, error) { return NewIPPTarget(parsed) },
	"ipps":        func(parsed *ParsedURL) (Sender, error) { return NewIPPTarget(parsed) },
	"cups":        func(parsed *ParsedURL) (Sender, error) { return NewIPPTarget(parsed) },
	"cupss":       func(parsed *ParsedURL) (Sender, error) { return NewIPPTarget(parsed) },
	"groundmail":  func(parsed *ParsedURL) (Sender, error) { return NewGroundmailTarget(parsed) },
	"kakaotalk":   func(parsed *ParsedURL) (Sender, error) { return NewKakaoTalkTarget(parsed) },
	"kakao":       func(parsed *ParsedURL) (Sender, error) { return NewKakaoTalkTarget(parsed) },
	"telegram": func(parsed *ParsedURL) (Sender, error) {
		return NewTelegramTarget(parsed)
	},
	"tgram": func(parsed *ParsedURL) (Sender, error) {
		return NewTelegramTarget(parsed)
	},
	"threema": func(parsed *ParsedURL) (Sender, error) {
		return NewThreemaTarget(parsed)
	},
	"toot": func(parsed *ParsedURL) (Sender, error) {
		return NewMastodonTarget(parsed)
	},
	"toots": func(parsed *ParsedURL) (Sender, error) {
		return NewMastodonTarget(parsed)
	},
	"trigv": func(parsed *ParsedURL) (Sender, error) {
		return NewTrigvTarget(parsed)
	},
	"trigvs": func(parsed *ParsedURL) (Sender, error) {
		return NewTrigvTarget(parsed)
	},
	"tweet": func(parsed *ParsedURL) (Sender, error) {
		return NewTwitterTarget(parsed)
	},
	"twilio": func(parsed *ParsedURL) (Sender, error) {
		return NewTwilioTarget(parsed)
	},
	"twist": func(parsed *ParsedURL) (Sender, error) {
		return NewTwistTarget(parsed)
	},
	"twitter": func(parsed *ParsedURL) (Sender, error) {
		return NewTwitterTarget(parsed)
	},
	"vapid": func(parsed *ParsedURL) (Sender, error) {
		return NewVapidTarget(parsed)
	},
	"victorops": func(parsed *ParsedURL) (Sender, error) {
		return NewSplunkTarget(parsed)
	},
	"voipms": func(parsed *ParsedURL) (Sender, error) {
		return NewVoipmsTarget(parsed)
	},
	"vonage": func(parsed *ParsedURL) (Sender, error) {
		return NewVonageTarget(parsed)
	},
	"webex": func(parsed *ParsedURL) (Sender, error) {
		return NewWebexTeamsTarget(parsed)
	},
	"wecombot": func(parsed *ParsedURL) (Sender, error) {
		return NewWeComBotTarget(parsed)
	},
	"whatsapp": func(parsed *ParsedURL) (Sender, error) {
		return NewWhatsAppTarget(parsed)
	},
	"windows": func(parsed *ParsedURL) (Sender, error) {
		return NewWindowsTarget(parsed)
	},
	"workflow": func(parsed *ParsedURL) (Sender, error) {
		return NewWorkflowsTarget(parsed)
	},
	"workflows": func(parsed *ParsedURL) (Sender, error) {
		return NewWorkflowsTarget(parsed)
	},
	"wxpusher": func(parsed *ParsedURL) (Sender, error) {
		return NewWxPusherTarget(parsed)
	},
	"wxteams": func(parsed *ParsedURL) (Sender, error) {
		return NewWebexTeamsTarget(parsed)
	},
	"x": func(parsed *ParsedURL) (Sender, error) {
		return NewTwitterTarget(parsed)
	},
	"xbmc": func(parsed *ParsedURL) (Sender, error) {
		return NewXBMCTarget(parsed)
	},
	"xbmcs": func(parsed *ParsedURL) (Sender, error) {
		return NewXBMCTarget(parsed)
	},
	"xml": func(parsed *ParsedURL) (Sender, error) {
		return NewXMLTarget(parsed)
	},
	"xmls": func(parsed *ParsedURL) (Sender, error) {
		return NewXMLTarget(parsed)
	},
	"zulip": func(parsed *ParsedURL) (Sender, error) {
		return NewZulipTarget(parsed)
	},
}
