# Changelog for apprise-go

This project maintains its own release version. Compatibility with upstream
`caronc/apprise` releases is tracked separately via
`internal/version.UpstreamVersion`.
## 0.4.3 (2026-12-29)

### Fixes

- update module github.com/coder/websocket to v1.8.17 (#147)
- update module github.com/decred/dcrd/dcrec/secp256k1/v4 to v4.4.1 (#148)
- update module golang.org/x/crypto to v0.62.0 (#135)
- update fiatjaf.com/nostr digest to 8f05cbe (#150)
- update github.com/gomarkdown/markdown digest to 2fb8428 (#134)
- check WxPusher acknowledgments before reporting success (#153)

## 0.4.2 (2026-12-21)

### Features

- port Apprise 2.4.0 (#145)

## 0.4.1 (2026-11-25)

### Features

- add WPUSH notification provider
- port Apprise 2.1.0 providers and notification behavior
- implement same-user SAS device verification
- complete Apprise 2.1.0 compatibility (#110)
- add WPUSH notification provider (#100)

### Fixes

- harden WPUSH Send against CodeRabbit findings
- reject boolean WPUSH response codes
- require explicit WPUSH JSON code 0
- disable redirects on WPUSH Send
- preserve reviewed versions and resume asset builds (#108)
- upload assets without concurrent release metadata updates
- align incident actions and threaded provider options
- bound resolved templates and preserve numeric defaults
- require integer timestamps for SAS requests
- preserve the bounded SAS long-poll timeout
- retain verified identities across sender instances
- preserve AMQP bounds on 32-bit platforms
- verify fresh encrypted Matrix golden captures
- preserve Telegram notification line spacing
- install native headers for Python parity dependencies
- pin compressed fixture encoding across Python versions
- isolate release builds and upstream job credentials
- repair Telegram spacing and refresh dependencies (#111)
- retain contributor redirect protection on current main
- update github.com/gomarkdown/markdown digest to 1814b85 (#123)
- update module github.com/rabbitmq/amqp091-go to v1.17.0 (#125)
- update module golang.org/x/net to v0.63.0 (#128)

## 0.4.0 (2026-10-27)

### Features

- add WPUSH notification provider
- port Apprise 2.1.0 providers and notification behavior
- implement same-user SAS device verification
- complete Apprise 2.1.0 compatibility (#110)
- add WPUSH notification provider (#100)

### Fixes

- harden WPUSH Send against CodeRabbit findings
- reject boolean WPUSH response codes
- require explicit WPUSH JSON code 0
- disable redirects on WPUSH Send
- preserve reviewed versions and resume asset builds (#108)
- upload assets without concurrent release metadata updates
- align incident actions and threaded provider options
- bound resolved templates and preserve numeric defaults
- require integer timestamps for SAS requests
- preserve the bounded SAS long-poll timeout
- retain verified identities across sender instances
- preserve AMQP bounds on 32-bit platforms
- verify fresh encrypted Matrix golden captures
- preserve Telegram notification line spacing
- install native headers for Python parity dependencies
- pin compressed fixture encoding across Python versions
- isolate release builds and upstream job credentials
- repair Telegram spacing and refresh dependencies (#111)
- retain contributor redirect protection on current main

## 0.3.4 (2026-10-26)

### Fixes

- repair provider requests and Matrix delivery

## 0.3.3 (2026-08-31)

### Features

- restore provider parity with upstream apprise v1.13.0 (#96)
- port upstream Apprise v1.13.1 fixes (#98)

## 0.3.2 (2026-08-14)

### Fixes

- advance the transaction ID between events within a notification (#91)

## 0.3.1 (2026-08-13)

### Fixes

- generate a unique transaction ID for access-token sends (#87)

## 0.3.0 (2026-08-06)

### Breaking Changes

- sync port to apprise 1.12.0 (#84)

## 0.2.8 (2026-07-05)

### Features

- support notification attachments (#74)

## 0.2.7 (2026-07-03)

### Features

- support html and markdown message formats (#69)

## 0.2.6 (2026-05-21)

### Fixes

- match apprise help and option errors (#62)

## 0.2.5 (2026-05-21)

### Fixes

- handle Telegram format conversion edge cases (#60)

## 0.2.4 (2026-05-20)

### Fixes

- telegram formatting and yaml config validation (#57)

## 0.2.3 (2026-05-19)

### Fixes

- config tag parity regressions (#55)

## 0.2.2 (2026-05-18)

### Features

- Expose public Go API (#53)

## 0.2.1 (2026-05-18)

### Fixes

- update module golang.org/x/crypto to v0.48.0 (#38)
- honor CLI input format for formatted notifications (#50)
- update module golang.org/x/net to v0.54.0 (#42)
- config tag group resolution (#49)
- update github.com/gomarkdown/markdown digest to 7d523f7 (#41)
- add valid Dependabot config (#52)

## 0.2.0 (2026-02-01)

### Features

- full parity with non-http endpoints (and parity reports) (#34)

### Fixes

- resolve codeql scanning warnings (#36)

## 0.1.10 (2026-01-31)

### Features

- add mailto SMTP support and parity coverage (#32)

## 0.1.9 (2026-01-28)

### Features

- add arm and 32 bit builds (#26)

## 0.1.8 (2026-01-28)

### Features

- cli add schema details and storage support (#24)

## 0.1.7 (2026-01-25)

### Features

- add windows builds

## 0.1.6 (2026-01-25)

### Fixes

- code signature flag single line input

## 0.1.5 (2026-01-25)

### Fixes

- hardened runtime flag

## 0.1.4 (2026-01-25)

### Fixes

- Build with -trimpath and add macOS notarize

## 0.1.3 (2026-01-25)

### Fixes

- swap all actions to version numbers as the shas must be complete

## 0.1.2 (2026-01-25)

### Fixes

- incorrect sha on build

## 0.1.1 (2026-01-25)

### Features

- Refactor image URL handling to raw.githubusercontent
- add macos builds
- build binary
- fully reproduce apprise in Go
- add form/xml notifiers and schema coverage
- add json notifier and cli runner
- initial commit

### Fixes

- update parity checks to ignore asset URL changes
- use upstream version instead of version
- update module golang.org/x/crypto to v0.47.0
