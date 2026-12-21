package parity

import "github.com/unraid/apprise-go/internal/notify"

type requestSender interface {
	Send(body, title string, notifyType notify.NotifyType) error
}

type buildTargetFunc func(parsed *notify.ParsedURL) (requestSender, error)

var providerBuilders = map[string]buildTargetFunc{
	"kakaotalk":     func(p *notify.ParsedURL) (requestSender, error) { return notify.NewKakaoTalkTarget(p) },
	"groundmail":    func(p *notify.ParsedURL) (requestSender, error) { return notify.NewGroundmailTarget(p) },
	"cups":          func(p *notify.ParsedURL) (requestSender, error) { return notify.NewIPPTarget(p) },
	"ipp":           func(p *notify.ParsedURL) (requestSender, error) { return notify.NewIPPTarget(p) },
	"opsimate":      func(p *notify.ParsedURL) (requestSender, error) { return notify.NewOpsiMateTarget(p) },
	"instagram":     func(p *notify.ParsedURL) (requestSender, error) { return notify.NewInstagramTarget(p) },
	"xmatters":      func(p *notify.ParsedURL) (requestSender, error) { return notify.NewXMattersTarget(p) },
	"firehydrant":   func(p *notify.ParsedURL) (requestSender, error) { return notify.NewFireHydrantTarget(p) },
	"callmemcp":     func(p *notify.ParsedURL) (requestSender, error) { return notify.NewCallMeMCPTarget(p) },
	"vikunja":       func(p *notify.ParsedURL) (requestSender, error) { return notify.NewVikunjaTarget(p) },
	"vk":            func(p *notify.ParsedURL) (requestSender, error) { return notify.NewVKTarget(p) },
	"whapi":         func(p *notify.ParsedURL) (requestSender, error) { return notify.NewWhapiTarget(p) },
	"waha":          func(p *notify.ParsedURL) (requestSender, error) { return notify.NewWAHATarget(p) },
	"max":           func(p *notify.ParsedURL) (requestSender, error) { return notify.NewMAXTarget(p) },
	"wirepusher":    func(p *notify.ParsedURL) (requestSender, error) { return notify.NewWirePusherTarget(p) },
	"taskade":       func(p *notify.ParsedURL) (requestSender, error) { return notify.NewTaskadeTarget(p) },
	"bale":          func(p *notify.ParsedURL) (requestSender, error) { return notify.NewBaleTarget(p) },
	"opush":         func(p *notify.ParsedURL) (requestSender, error) { return notify.NewOpushTarget(p) },
	"notifyapp":     func(p *notify.ParsedURL) (requestSender, error) { return notify.NewNotifyAppTarget(p) },
	"anypush":       func(p *notify.ParsedURL) (requestSender, error) { return notify.NewAnypushTarget(p) },
	"awswhatsapp":   func(p *notify.ParsedURL) (requestSender, error) { return notify.NewAWSWhatsAppTarget(p) },
	"sparetext":     func(p *notify.ParsedURL) (requestSender, error) { return notify.NewSparetextTarget(p) },
	"callmebot":     func(p *notify.ParsedURL) (requestSender, error) { return notify.NewCallMeBotTarget(p) },
	"acs":           func(p *notify.ParsedURL) (requestSender, error) { return notify.NewACSTarget(p) },
	"teltonika":     func(p *notify.ParsedURL) (requestSender, error) { return notify.NewTeltonikaTarget(p) },
	"gupshup":       func(p *notify.ParsedURL) (requestSender, error) { return notify.NewGupshupTarget(p) },
	"telesign":      func(p *notify.ParsedURL) (requestSender, error) { return notify.NewTelesignTarget(p) },
	"smstunnel":     func(p *notify.ParsedURL) (requestSender, error) { return notify.NewSMSTunnelTarget(p) },
	"cm":            func(p *notify.ParsedURL) (requestSender, error) { return notify.NewCMTarget(p) },
	"textbee":       func(p *notify.ParsedURL) (requestSender, error) { return notify.NewTextbeeTarget(p) },
	"kaleyra":       func(p *notify.ParsedURL) (requestSender, error) { return notify.NewKaleyraTarget(p) },
	"nextmsg":       func(p *notify.ParsedURL) (requestSender, error) { return notify.NewNextMsgTarget(p) },
	"infobip":       func(p *notify.ParsedURL) (requestSender, error) { return notify.NewInfobipTarget(p) },
	"notifly":       func(p *notify.ParsedURL) (requestSender, error) { return notify.NewNotiflyTarget(p) },
	"cliq":          func(p *notify.ParsedURL) (requestSender, error) { return notify.NewCliqTarget(p) },
	"github":        func(p *notify.ParsedURL) (requestSender, error) { return notify.NewGitHubTarget(p) },
	"mobilemessage": func(p *notify.ParsedURL) (requestSender, error) { return notify.NewMobileMessageTarget(p) },
	"lfg":           func(p *notify.ParsedURL) (requestSender, error) { return notify.NewLFGAlarmTarget(p) },
	"youlmk":        func(p *notify.ParsedURL) (requestSender, error) { return notify.NewYouLMKTarget(p) },
	"zalo":          func(p *notify.ParsedURL) (requestSender, error) { return notify.NewZaloTarget(p) },
	"onebot":        func(p *notify.ParsedURL) (requestSender, error) { return notify.NewOneBotTarget(p) },
	"telnyx":        func(p *notify.ParsedURL) (requestSender, error) { return notify.NewTelnyxTarget(p) },
	"betterstack":   func(p *notify.ParsedURL) (requestSender, error) { return notify.NewBetterStackTarget(p) },
	"goalert":       func(p *notify.ParsedURL) (requestSender, error) { return notify.NewGoAlertTarget(p) },
	"gorush":        func(p *notify.ParsedURL) (requestSender, error) { return notify.NewGorushTarget(p) },
	"wpush":         func(p *notify.ParsedURL) (requestSender, error) { return notify.NewWPushTarget(p) },
	"ilert":         func(p *notify.ParsedURL) (requestSender, error) { return notify.NewIncidentServiceTarget(p) },
	"incidentio":    func(p *notify.ParsedURL) (requestSender, error) { return notify.NewIncidentServiceTarget(p) },
	"squadcast":     func(p *notify.ParsedURL) (requestSender, error) { return notify.NewIncidentServiceTarget(p) },
	"apprise": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewAppriseTarget(parsed)
	},
	"discord": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewDiscordTarget(parsed)
	},
	"bark": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewBarkTarget(parsed)
	},
	"freemobile": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewFreeMobileTarget(parsed)
	},
	"gchat": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewGoogleChatTarget(parsed)
	},
	"feishu": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewFeishuTarget(parsed)
	},
	"lark": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewLarkTarget(parsed)
	},
	"lauther": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewLautherTarget(parsed)
	},
	"webex": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewWebexTeamsTarget(parsed)
	},
	"line": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewLineTarget(parsed)
	},
	"guilded": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewGuildedTarget(parsed)
	},
	"dot": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewDotTarget(parsed)
	},
	"splunk": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSplunkTarget(parsed)
	},
	"workflow": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewWorkflowsTarget(parsed)
	},
	"flock": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewFlockTarget(parsed)
	},
	"hassio": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewHomeAssistantTarget(parsed)
	},
	"emby": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewEmbyTarget(parsed)
	},
	"kodi": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewXBMCTarget(parsed)
	},
	"kumulos": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewKumulosTarget(parsed)
	},
	"nctalk": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewNextcloudTalkTarget(parsed)
	},
	"httpsms": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewHttpSMSTarget(parsed)
	},
	"d7sms": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewD7NetworksTarget(parsed)
	},
	"atalk": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewAfricasTalkingTarget(parsed)
	},
	"kavenegar": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewKavenegarTarget(parsed)
	},
	"clickatell": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewClickatellTarget(parsed)
	},
	"clicksend": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewClickSendTarget(parsed)
	},
	"46elks": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewFortySixElksTarget(parsed)
	},
	"seven": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSevenTarget(parsed)
	},
	"msgbird": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewMessageBirdTarget(parsed)
	},
	"msg91": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewMSG91Target(parsed)
	},
	"plivo": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPlivoTarget(parsed)
	},
	"vonage": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewVonageTarget(parsed)
	},
	"twilio": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewTwilioTarget(parsed)
	},
	"bulkvs": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewBulkVSTarget(parsed)
	},
	"bulksms": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewBulkSMSTarget(parsed)
	},
	"burstsms": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewBurstSMSTarget(parsed)
	},
	"smseagle": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSMSEagleTarget(parsed)
	},
	"smsmanager": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSMSManagerTarget(parsed)
	},
	"sfr": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSFRTarget(parsed)
	},
	"voipms": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewVoipmsTarget(parsed)
	},
	"sinch": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSinchTarget(parsed)
	},
	"signal": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSignalTarget(parsed)
	},
	"signalgrid": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSignalgridTarget(parsed)
	},
	"whatsapp": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewWhatsAppTarget(parsed)
	},
	"evolution": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewEvolutionTarget(parsed)
	},
	"kook": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewKookTarget(parsed)
	},
	"serwersms": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSerwerSMSTarget(parsed)
	},
	"octopush": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewOctopushTarget(parsed)
	},
	"eight00com": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewEight00comTarget(parsed)
	},
	"exotel": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewExotelTarget(parsed)
	},
	"smsc": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSMSCTarget(parsed)
	},
	"notifyre": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewNotifyreTarget(parsed)
	},
	"mailersend": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewMailerSendTarget(parsed)
	},
	"postmark": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPostmarkTarget(parsed)
	},
	"humhub": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewHumHubTarget(parsed)
	},
	"pushward": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPushWardTarget(parsed)
	},
	"groupme": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewGroupMeTarget(parsed)
	},
	"zoom": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewZoomTarget(parsed)
	},
	"viber": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewViberTarget(parsed)
	},
	"flowtriq": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewFlowtriqTarget(parsed)
	},
	"jellyfin": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewEmbyTarget(parsed)
	},
	"stackfield": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewStackfieldTarget(parsed)
	},
	"ryver": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewRyverTarget(parsed)
	},
	"zulip": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewZulipTarget(parsed)
	},
	"rocket": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewRocketChatTarget(parsed)
	},
	"slack": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSlackTarget(parsed)
	},
	"revolt": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewRevoltTarget(parsed)
	},
	"mmost": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewMattermostTarget(parsed)
	},
	"dingtalk": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewDingTalkTarget(parsed)
	},
	"join": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewJoinTarget(parsed)
	},
	"pagertree": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPagerTreeTarget(parsed)
	},
	"pagerduty": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPagerDutyTarget(parsed)
	},
	"opsgenie": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewOpsgenieTarget(parsed)
	},
	"jira": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewJiraTarget(parsed)
	},
	"wechat": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewWeChatTarget(parsed)
	},
	"ringc": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewRingCentralTarget(parsed)
	},
	"sogs": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSOGSTarget(parsed)
	},
	"fluxer": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewFluxerTarget(parsed)
	},
	"matrix": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewMatrixTarget(parsed)
	},
	"wecombot": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewWeComBotTarget(parsed)
	},
	"chanify": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewChanifyTarget(parsed)
	},
	"form": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewFormTarget(parsed)
	},
	"gotify": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewGotifyTarget(parsed)
	},
	"fcm": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewFCMTarget(parsed)
	},
	"ifttt": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewIFTTTTarget(parsed)
	},
	"json": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewJSONTarget(parsed)
	},
	"misskey": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewMisskeyTarget(parsed)
	},
	"notica": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewNoticaTarget(parsed)
	},
	"notifico": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewNotificoTarget(parsed)
	},
	"ntfy": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewNtfyTarget(parsed)
	},
	"reddit": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewRedditTarget(parsed)
	},
	"office365": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewOffice365Target(parsed)
	},
	"ses": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSESTarget(parsed)
	},
	"sns": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSNSTarget(parsed)
	},
	"twitter": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewTwitterTarget(parsed)
	},
	"twist": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewTwistTarget(parsed)
	},
	"vapid": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewVapidTarget(parsed)
	},
	"prowl": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewProwlTarget(parsed)
	},
	"push": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewTechulusPushTarget(parsed)
	},
	"pushbullet": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPushbulletTarget(parsed)
	},
	"pushdeer": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPushDeerTarget(parsed)
	},
	"pushed": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPushedTarget(parsed)
	},
	"pushjet": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPushjetTarget(parsed)
	},
	"pushme": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPushMeTarget(parsed)
	},
	"pushplus": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPushplusTarget(parsed)
	},
	"smtp2go": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSMTP2GoTarget(parsed)
	},
	"sendpulse": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSendPulseTarget(parsed)
	},
	"sendgrid": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSendGridTarget(parsed)
	},
	"sparkpost": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSparkPostTarget(parsed)
	},
	"resend": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewResendTarget(parsed)
	},
	"brevo": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewBrevoTarget(parsed)
	},
	"mailgun": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewMailgunTarget(parsed)
	},
	"pushy": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPushyTarget(parsed)
	},
	"pushover": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPushoverTarget(parsed)
	},
	"qq": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewQQTarget(parsed)
	},
	"schan": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewServerChanTarget(parsed)
	},
	"dapnet": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewDapnetTarget(parsed)
	},
	"enigma2": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewEnigma2Target(parsed)
	},
	"notifiarr": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewNotifiarrTarget(parsed)
	},
	"pinglet": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPingletTarget(parsed)
	},
	"pingram": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPingramTarget(parsed)
	},
	"trigv": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewTrigvTarget(parsed)
	},
	"onesignal": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewOneSignalTarget(parsed)
	},
	"parsep": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewParsePlatformTarget(parsed)
	},
	"wxpusher": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewWxPusherTarget(parsed)
	},
	"spike": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSpikeTarget(parsed)
	},
	"synology": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSynologyTarget(parsed)
	},
	"strmlabs": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewStreamlabsTarget(parsed)
	},
	"threema": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewThreemaTarget(parsed)
	},
	"psafer": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewPushSaferTarget(parsed)
	},
	"tgram": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewTelegramTarget(parsed)
	},
	"lametric": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewLametricTarget(parsed)
	},
	"bluesky": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewBlueskyTarget(parsed)
	},
	"ncloud": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewNextcloudTarget(parsed)
	},
	"mastodon": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewMastodonTarget(parsed)
	},
	"signl4": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSignl4Target(parsed)
	},
	"spugpush": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSpugpushTarget(parsed)
	},
	"spush": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewSimplePushTarget(parsed)
	},
	"xml": func(parsed *notify.ParsedURL) (requestSender, error) {
		return notify.NewXMLTarget(parsed)
	},
}
