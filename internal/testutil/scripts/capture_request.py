import argparse
import base64
import datetime
import hashlib
import inspect
import json
import os
import subprocess
import sys
import types
from pathlib import Path
from urllib.parse import parse_qs, urlparse

import requests


def ensure_yaml():
    try:
        import yaml  # noqa: F401

        return
    except Exception:
        pass

    yaml_stub = types.ModuleType("yaml")
    yaml_stub.safe_load = lambda *args, **kwargs: {}
    yaml_stub.safe_dump = lambda *args, **kwargs: ""
    sys.modules["yaml"] = yaml_stub


def ensure_markdown():
    try:
        import markdown  # noqa: F401

        return
    except Exception:
        pass

    markdown_stub = types.ModuleType("markdown")
    markdown_stub.markdown = lambda value, *args, **kwargs: value
    sys.modules["markdown"] = markdown_stub


def ensure_cryptography():
    try:
        import cryptography  # noqa: F401

        return
    except Exception:
        pass

    crypto = types.ModuleType("cryptography")
    exceptions = types.ModuleType("cryptography.exceptions")

    class UnsupportedAlgorithm(Exception):
        pass

    exceptions.UnsupportedAlgorithm = UnsupportedAlgorithm

    hazmat = types.ModuleType("cryptography.hazmat")
    backends = types.ModuleType("cryptography.hazmat.backends")
    hazmat.backends = backends

    primitives = types.ModuleType("cryptography.hazmat.primitives")
    asymmetric = types.ModuleType("cryptography.hazmat.primitives.asymmetric")
    hashes = types.ModuleType("cryptography.hazmat.primitives.hashes")
    serialization = types.ModuleType("cryptography.hazmat.primitives.serialization")
    primitives.asymmetric = asymmetric
    primitives.hashes = hashes
    primitives.serialization = serialization

    crypto.exceptions = exceptions
    crypto.hazmat = hazmat
    sys.modules["cryptography"] = crypto
    sys.modules["cryptography.exceptions"] = exceptions
    sys.modules["cryptography.hazmat"] = hazmat
    sys.modules["cryptography.hazmat.backends"] = backends
    sys.modules["cryptography.hazmat.primitives"] = primitives
    sys.modules["cryptography.hazmat.primitives.asymmetric"] = asymmetric
    sys.modules["cryptography.hazmat.primitives.hashes"] = hashes
    sys.modules["cryptography.hazmat.primitives.serialization"] = serialization


ensure_yaml()
ensure_markdown()
ensure_cryptography()

from apprise.common import NotifyFormat, NotifyType

import apprise
from apprise import AppriseAsset

DROP_HEADERS = {"x-apprise-id", "x-apprise-recursion-count"}
# content-range is kept because it is the whole protocol of a chunked upload
# session; dropping it would leave the part of the request most worth checking
# uncompared.
KEEP_HEADERS = {
	"idempotency-key",
    "content-type",
    "accept",
    "accepts",
    "authorization",
    "content-range",
    "api-token",
    "api-key",
    "apikey",
}

BLUESKY_CREATED_AT = "2024-01-01T00:00:00Z"
CACHE_VERSION = 32

# How many requests still have to fail before the mocks answer normally. Set
# from --fail-first, and the only way to reach a retry path: every mock here
# answers 200, so neither implementation ever re-sends without it.
_FAIL_BUDGET = 0
# A recipient device for Matrix end-to-end encryption. Upstream verifies the
# signatures on device keys and one-time keys before it will encrypt to a
# device, so the mock signs them with upstream's own account implementation
# rather than returning fixed strings that would be rejected.
_MATRIX_E2EE_USER = "@target:example.com"
_MATRIX_E2EE_DEVICE = "TARGETDEVICE"
_matrix_e2ee_account = None


def matrix_e2ee_account():
    global _matrix_e2ee_account
    if _matrix_e2ee_account is None:
        from apprise.plugins.matrix.e2ee import MatrixOlmAccount

        from matrix_receipt import RECEIVER_IDENTITY, RECEIVER_SIGNING, RECEIVER_OTK

        _matrix_e2ee_account = MatrixOlmAccount(
            ik_priv_b64=base64.b64encode(RECEIVER_IDENTITY).decode("ascii"),
            sk_priv_b64=base64.b64encode(RECEIVER_SIGNING).decode("ascii"),
            fallback_otk={"id": "fixture", "sk": base64.b64encode(RECEIVER_OTK).decode("ascii")},
        )
    return _matrix_e2ee_account


def matrix_e2ee_device_keys():
    account = matrix_e2ee_account()
    return {
        "device_keys": {
            _MATRIX_E2EE_USER: {
                _MATRIX_E2EE_DEVICE: account.device_keys_payload(
                    _MATRIX_E2EE_USER, _MATRIX_E2EE_DEVICE
                )
            }
        }
    }


def matrix_e2ee_claimed_key():
    account = matrix_e2ee_account()
    otks = account.fallback_keys_payload(
        _MATRIX_E2EE_USER, _MATRIX_E2EE_DEVICE
    )
    key_id, key_obj = next(iter(otks.items()))
    return {
        "one_time_keys": {
            _MATRIX_E2EE_USER: {_MATRIX_E2EE_DEVICE: {key_id: key_obj}}
        }
    }


CACHE_ENV = "APPRISE_CAPTURE_CACHE"
CACHE_DIR_ENV = "APPRISE_CAPTURE_CACHE_DIR"
CACHE_SUBDIR = ".tmp/pycapture"


def cache_enabled():
    value = os.environ.get(CACHE_ENV, "").strip().lower()
    if value in {"0", "false", "no", "off"}:
        return False
    return True


def find_repo_root(start):
    current = start
    while True:
        if (current / "go.mod").exists() and (current / "internal").is_dir():
            return current
        parent = current.parent
        if parent == current:
            return None
        current = parent


def cache_dir():
    explicit = os.environ.get(CACHE_DIR_ENV, "").strip()
    if explicit:
        return Path(explicit)
    here = Path(__file__).resolve()
    root = find_repo_root(here)
    if root is None:
        return Path.cwd() / CACHE_SUBDIR
    return root / CACHE_SUBDIR


def apprise_repo_root():
    try:
        import apprise as apprise_module

        path = Path(apprise_module.__file__).resolve()
    except Exception:
        return None

    current = path.parent
    while True:
        if (current / ".git").exists():
            return current
        if (current / "pyproject.toml").exists() and (current / "apprise").is_dir():
            return current
        parent = current.parent
        if parent == current:
            return None
        current = parent


def apprise_git_sha():
    root = apprise_repo_root()
    if root is None:
        return ""
    try:
        output = subprocess.check_output(
            ["git", "-C", str(root), "rev-parse", "HEAD"],
            stderr=subprocess.DEVNULL,
        )
    except Exception:
        return ""
    return output.decode("utf-8", "replace").strip()


def stable_attachment_cache_entries(attachments):
    entries = []
    for attachment in attachments or []:
        parsed = urlparse(attachment)
        if parsed.scheme in ("http", "https"):
            entries.append({"kind": "url", "value": attachment})
            continue

        path = Path(parsed.path) if parsed.scheme == "file" else Path(attachment)
        if path.is_file():
            try:
                data = path.read_bytes()
            except OSError:
                entries.append({"kind": "path", "name": path.name})
                continue
            entries.append(
                {
                    "kind": "file",
                    "name": path.name,
                    "size": len(data),
                    "sha256": hashlib.sha256(data).hexdigest(),
                    "query": parsed.query,
                }
            )
            continue

        entries.append({"kind": "path", "name": path.name or attachment})
    return entries


def script_sha():
    try:
        return hashlib.sha256(Path(__file__).resolve().read_bytes()).hexdigest()
    except OSError:
        return ""


def referenced_file_shas(url):
    """Return a sha for every local file the URL's query points at.

    Only readable regular files are considered, so an ordinary query value
    that happens to look like a path costs nothing.
    """
    try:
        query = urlparse(url).query
    except ValueError:
        return {}

    shas = {}
    for key, values in parse_qs(query, keep_blank_values=True).items():
        for value in values:
            candidate = value.strip()
            if not candidate:
                continue
            candidate = candidate[len("file://"):] if candidate.startswith("file://") else candidate
            path = Path(candidate)
            if not path.is_absolute():
                path = Path.cwd() / path
            try:
                if not path.is_file():
                    continue
                shas[f"{key}:{value}"] = hashlib.sha256(path.read_bytes()).hexdigest()
            except OSError:
                continue

    return shas


def referenced_file_shas_for(paths):
    """Return a sha for each readable path, so editing an attachment
    invalidates the capture that used it."""
    shas = {}
    for raw in paths:
        candidate = Path(str(raw).strip())
        try:
            if candidate.is_file():
                shas[str(candidate)] = hashlib.sha256(candidate.read_bytes()).hexdigest()
        except OSError:
            continue

    return shas


def cache_key(url, body, title, notify_type, body_format, attach=None):
    notify_name = notify_type.name if hasattr(notify_type, "name") else str(notify_type)
    try:
        import apprise as apprise_module

        apprise_version = getattr(apprise_module, "__version__", "")
    except Exception:
        apprise_version = ""
    key = {
        "version": CACHE_VERSION,
        "matrix_receipt_sha256": hashlib.sha256(Path(__file__).with_name("matrix_receipt.py").read_bytes()).hexdigest(),
        "url": url,
        "body": body,
        "title": title,
        "notify_type": notify_name,
        "body_format": body_format,
        # The forced-failure budget changes what upstream does, so a capture
        # taken with one must not be served for a request without it.
        "fail_first": _FAIL_BUDGET,
        # An attachment shapes the request, so it belongs in the key.
        "attach": sorted(attach or []),
        "attach_shas": referenced_file_shas_for(attach or []),
        "attachments": stable_attachment_cache_entries(attach or []),
        "apprise_version": apprise_version,
        "apprise_sha": apprise_git_sha(),
        # The mocked responses live in this script, so a change to it must
        # invalidate cached captures.
        "script_sha": script_sha(),
        # A URL may point at a local file whose contents shape the request —
        # a payload template, for instance. Editing that file changes the
        # capture without changing the URL, so it has to be part of the key.
        "referenced_files": referenced_file_shas(url),
        "python_version": sys.version,
        "requests_version": getattr(requests, "__version__", ""),
        "env": {
            "APPRISE_FIXED_TIME": os.environ.get("APPRISE_FIXED_TIME", ""),
            "APPRISE_OAUTH_NONCE": os.environ.get("APPRISE_OAUTH_NONCE", ""),
            "APPRISE_OAUTH_TIMESTAMP": os.environ.get("APPRISE_OAUTH_TIMESTAMP", ""),
            "APPRISE_VAPID_TEST_JWT": os.environ.get("APPRISE_VAPID_TEST_JWT", ""),
            "APPRISE_VAPID_TEST_PUBLIC_KEY": os.environ.get(
                "APPRISE_VAPID_TEST_PUBLIC_KEY", ""
            ),
            "APPRISE_VAPID_TEST_ENCRYPTED": os.environ.get(
                "APPRISE_VAPID_TEST_ENCRYPTED", ""
            ),
            "APPRISE_SIMPLEPUSH_TEST_NONCE": os.environ.get(
                "APPRISE_SIMPLEPUSH_TEST_NONCE", ""
            ),
            "APPRISE_BARK_TEST_IV": os.environ.get("APPRISE_BARK_TEST_IV", ""),
        },
    }
    payload = json.dumps(key, sort_keys=True, separators=(",", ":")).encode("utf-8")
    # codeql[py/weak-sensitive-data-hashing] - cache key only.
    digest = hashlib.sha256(payload).hexdigest()
    return digest


def load_cache(url, body, title, notify_type, body_format, attach=None):
    if not cache_enabled():
        return None, None
    digest = cache_key(url, body, title, notify_type, body_format, attach)
    root = cache_dir()
    path = root / f"{digest}.json"
    if not path.exists():
        return None, path
    try:
        raw = path.read_text(encoding="utf-8")
        payload = json.loads(raw)
    except Exception:
        return None, path

    if isinstance(payload, list):
        payload = {"requests": payload, "success": None}
    return payload, path


def store_cache(path, payload):
    if path is None:
        return
    try:
        path.parent.mkdir(parents=True, exist_ok=True)
        tmp = path.with_suffix(path.suffix + f".tmp.{os.getpid()}")
        tmp.write_text(json.dumps(payload, separators=(",", ":")), encoding="utf-8")
        os.replace(tmp, path)
    except Exception:
        return


def normalize_headers(headers, keep_user_agent):
    normalized = {}
    for key, value in headers.items():
        if isinstance(value, bytes):
            value = value.decode("utf-8", "replace")
        lower = key.lower()
        if lower in DROP_HEADERS:
            continue
        if lower == "user-agent" and keep_user_agent:
            normalized[lower] = value
            continue
        if lower in KEEP_HEADERS or lower.startswith("x-"):
            normalized[lower] = value
    return normalized


# The multipart boundary Python invents for an email is random, so a capture
# would differ on every run and --check could never pass. Pinning it here is
# the same trick the frozen clock plays on the Date header; the Go comparison
# rewrites its own generated boundary to this before diffing.
def apply_fixed_mime_boundary():
    import email.generator

    # The generator asks its own class for a boundary, so the classmethod is
    # what has to be replaced; rebinding the module-level function of the same
    # name looks right and changes nothing.
    email.generator.Generator._make_boundary = classmethod(
        lambda cls, text=None: "APPRISE-PARITY-BOUNDARY"
    )


def apply_fixed_time():
    raw = os.environ.get("APPRISE_FIXED_TIME", "").strip()
    if not raw:
        return

    value = raw
    if value.endswith("Z"):
        value = value[:-1] + "+00:00"
    try:
        fixed = datetime.datetime.fromisoformat(value)
    except ValueError:
        return

    if fixed.tzinfo is None:
        fixed = fixed.replace(tzinfo=datetime.timezone.utc)

    class FixedDatetime(datetime.datetime):
        @classmethod
        def now(cls, tz=None):
            if tz is None:
                return fixed.replace(tzinfo=None)
            return fixed.astimezone(tz)

    try:
        import apprise.plugins.ses as ses

        ses.datetime = FixedDatetime
        import apprise.plugins.betterstack as betterstack
        betterstack.datetime = FixedDatetime
        import apprise.plugins.textbee as textbee

        textbee.datetime = FixedDatetime
        import apprise.plugins.acs as acs

        acs.formatdate = lambda **kwargs: fixed.strftime("%a, %d %b %Y %H:%M:%S GMT")
        import apprise.plugins.vikunja as vikunja
        vikunja.datetime = FixedDatetime
        import apprise.plugins.awswhatsapp as awswhatsapp
        from uuid import UUID

        awswhatsapp.datetime = FixedDatetime
        awswhatsapp.uuid4 = lambda: UUID("00000000-0000-4000-8000-000000000000")
    except Exception:
        pass

    try:
        import apprise.plugins.sns as sns

        sns.datetime = FixedDatetime
    except Exception:
        pass

    # Freeze payload timestamps at their call sites, leaving timers and the
    # encryption key lifecycle on the real clock.
    for module_name in ("slack", "matrix.base"):
        try:
            import importlib

            module = importlib.import_module("apprise.plugins." + module_name)
            module.time = lambda: fixed.timestamp()
        except ImportError:
            pass

    try:
        import apprise.plugins.dingtalk as dingtalk

        dingtalk.time = types.SimpleNamespace(time=lambda: fixed.timestamp())
    except Exception:
        pass

    try:
        import apprise.plugins.fcm.oauth as fcm_oauth

        fcm_oauth.datetime = FixedDatetime
    except Exception:
        pass

    try:
        import uuid as uuid_module
        import apprise.plugins.home_assistant as home_assistant
        import apprise.plugins.pagertree as pagertree
        import apprise.plugins.matrix.base as matrix_base

        fixed_uuid = lambda: uuid_module.UUID("00000000-0000-4000-8000-000000000000")
        home_assistant.uuid4 = fixed_uuid
        pagertree.uuid4 = fixed_uuid
        import importlib
        for module_name in (
            "ilert", "incidentio", "squadcast", "wpush", "mobilemessage",
            "trigv", "sparetext", "firehydrant",
        ):
            importlib.import_module("apprise.plugins." + module_name).uuid4 = fixed_uuid
        matrix_base.uuid = types.SimpleNamespace(uuid4=fixed_uuid)
        import apprise.attachment.memory as attachment_memory

        attachment_memory.uuid = types.SimpleNamespace(uuid4=fixed_uuid)
        # matrix.e2ee uses the original uuid module: one-time key IDs must
        # remain unique, or its fill-to-count loop can never terminate.
    except Exception:
        pass


def apply_store_fix():
    try:
        from apprise.plugins import N_MGR
    except Exception:
        return

    schemas = list(N_MGR.schemas()) if hasattr(N_MGR, "schemas") else list(N_MGR)
    for schema in schemas:
        plugin = N_MGR[schema]
        prop = inspect.getattr_static(plugin, "url_identifier", None)
        if isinstance(prop, property) and prop.fset is None:
            plugin.url_identifier = property(prop.fget, lambda _self, _value: None)


def apply_oauth_fixes():
    nonce = os.environ.get("APPRISE_OAUTH_NONCE")
    timestamp = os.environ.get("APPRISE_OAUTH_TIMESTAMP")
    if not nonce and not timestamp:
        return

    try:
        from oauthlib.oauth1 import rfc5849
    except Exception:
        return

    if nonce:
        rfc5849.generate_nonce = lambda: nonce
    if timestamp:
        rfc5849.generate_timestamp = lambda: timestamp


def apply_vapid_fixes():
    jwt_token = os.environ.get("APPRISE_VAPID_TEST_JWT")
    public_key = os.environ.get("APPRISE_VAPID_TEST_PUBLIC_KEY")
    encrypted = os.environ.get("APPRISE_VAPID_TEST_ENCRYPTED")

    if encrypted:
        try:
            encrypted_bytes = base64.b64decode(encrypted)
        except Exception:
            encrypted_bytes = None
        if encrypted_bytes is not None:
            try:
                import apprise.utils.pem as pem

                pem.ApprisePEMController.encrypt_webpush = (
                    lambda *_args, **_kwargs: encrypted_bytes
                )
            except Exception:
                pass

    if jwt_token:
        try:
            import apprise.plugins.vapid as vapid

            vapid.NotifyVapid._jwt_token = lambda _self, _audience: jwt_token
        except Exception:
            pass

    if public_key:
        try:
            import apprise.plugins.vapid as vapid

            vapid.NotifyVapid.public_key = property(lambda _self: public_key)
        except Exception:
            pass

    try:
        import apprise.plugins.vapid as vapid

        vapid.NotifyVapid.enabled = True
        if hasattr(vapid, "subscription"):
            vapid.subscription.CRYPTOGRAPHY_SUPPORT = True
        if hasattr(vapid, "_pem"):
            vapid._pem.PEM_SUPPORT = True
    except Exception:
        pass


def apply_simplepush_fixes():
    nonce_hex = os.environ.get("APPRISE_SIMPLEPUSH_TEST_NONCE")
    if not nonce_hex:
        return
    nonce = bytes.fromhex(nonce_hex)
    if len(nonce) != 24:
        raise ValueError("invalid Simplepush test nonce")
    import apprise.plugins.simplepush as simplepush
    if not simplepush.NOTIFY_SIMPLEPUSH_ENCRYPTION:
        return
    # Keep the deterministic hook local to this provider; Matrix and other
    # cryptographic code must retain their own randomness.
    simplepush.sodium = types.SimpleNamespace(**vars(simplepush.sodium))
    simplepush.sodium.randombytes = lambda n: nonce[:n]


def apply_bark_fixes():
    iv = os.environ.get("APPRISE_BARK_TEST_IV")
    if not iv:
        return
    try:
        import types

        import apprise.plugins.bark as bark

        bark.secrets = types.SimpleNamespace(token_urlsafe=lambda n, _iv=iv: _iv)
    except Exception:
        pass


def capture_request(url, body, title, notify_type, body_format=None, attach=None):
    cached, cache_path = load_cache(url, body, title, notify_type, body_format, attach)
    if cached is not None:
        return cached

    # Request traces compare payloads and order. Disable network pacing only
    # inside this mocked transport; retry waits retain their real behavior.
    from apprise.plugins.base import NotifyBase
    NotifyBase.throttle = lambda *_args, **_kwargs: None
    apply_fixed_time()
    apply_fixed_mime_boundary()
    apply_store_fix()
    apply_oauth_fixes()
    apply_vapid_fixes()
    apply_simplepush_fixes()
    apply_bark_fixes()

    captured = []

    original_request = requests.sessions.Session.request

    def patched_request(self, method, url, **kwargs):
        provided_headers = kwargs.get("headers") or {}
        explicit_user_agent = any(
            header.lower() == "user-agent" for header in provided_headers.keys()
        )

        # A raw file handle passed as data= is not read while the request is
        # prepared, so the capture would record its repr rather than the
        # bytes actually sent.
        raw_data = kwargs.get("data")
        if hasattr(raw_data, "read"):
            raw_data = raw_data.read()

        req = requests.Request(
            method=method,
            url=url,
            headers=provided_headers,
            data=raw_data,
            params=kwargs.get("params"),
            json=kwargs.get("json"),
            auth=kwargs.get("auth"),
            # Without this an attachment never reaches the prepared body and
            # the capture silently shows a request with no file in it.
            files=kwargs.get("files"),
        )
        prepared = self.prepare_request(req)
        req_body = prepared.body
        body_b64 = None
        if req_body is None:
            body_text = ""
        elif isinstance(req_body, bytes):
            try:
                body_text = req_body.decode("utf-8")
            except UnicodeDecodeError:
                # A binary body — an image attachment, say — cannot survive a
                # lossy decode, and a golden holding the mangled text would
                # never match a live request. Keep the bytes alongside it.
                body_text = req_body.decode("utf-8", "replace")
                body_b64 = base64.b64encode(req_body).decode("ascii")
        else:
            body_text = str(req_body)

        parsed = urlparse(prepared.url)
        if parsed.path.endswith("/xrpc/com.atproto.repo.createRecord"):
            try:
                payload = json.loads(body_text)
                record = payload.get("record")
                if isinstance(record, dict):
                    record["createdAt"] = BLUESKY_CREATED_AT
                    body_text = json.dumps(payload)
            except (TypeError, ValueError):
                pass

        if parsed.hostname == "api.vk.ru" and parsed.path == "/method/messages.send":
            fields = parse_qs(body_text, keep_blank_values=True)
            assert 0 < int(fields["random_id"][0]) < 2**31
            body_text = body_text.replace("random_id=" + fields["random_id"][0], "random_id=1", 1)

        record = {
            "method": prepared.method,
            "url": prepared.url,
            "headers": normalize_headers(prepared.headers, explicit_user_agent),
            "body": body_text,
        }
        if body_b64 is not None:
            record["body_b64"] = body_b64
        captured.append(record)

        response = requests.Response()
        response.status_code = 200
        hostname = parsed.hostname or ""
        if hostname.startswith("social-messaging.") and parsed.path == "/v1/whatsapp/media":
            response._content = b'{"mediaId":"fixture-media-id"}'
        elif hostname == "api.callmebot.com" and parsed.path == "/whatsapp.php":
            response._content = b"Message queued"
        elif hostname in ("sparetext.dev", "sparetext.example") and parsed.path == "/api/v1/media":
            response.status_code = 201
            response._content = b'{"media":{"id":"fixture-media"}}'
        elif hostname in ("sparetext.dev", "sparetext.example") and parsed.path == "/api/v1/messages":
            response.status_code = 202
            response._content = b'{"batchId":"fixture-batch"}'
        elif hostname == "teltonika.example" and parsed.path == "/api/login":
            response._content = b'{"success":true,"data":{"token":"fixture-session","expires":300}}'
        elif hostname == "teltonika.example" and parsed.path == "/api/modems/status":
            response._content = b'{"success":true,"data":[{"id":"1-1"},{"id":"2-1","primary":true}]}'
        elif hostname == "teltonika.example" and parsed.path == "/api/messages/actions/send":
            response._content = b'{"success":true}'
        elif hostname == "api.textbee.dev" and parsed.path == "/api/v1/gateway/send-sms":
            response._content = b'{"data":{"success":true}}'
        elif hostname == "kauth.kakao.com" and parsed.path == "/oauth/token":
            response._content = b'{"access_token":"fixture-kakao-access","expires_in":3600}'
        elif (provided_headers or {}).get("Content-Type") == "application/ipp":
            response._content = bytes((1, 1, 0, 0, 0, 0, 0, 1, 3))
        elif hostname == "callmemcp.com" and parsed.path == "/text":
            response._content = b'{"delivered":true}'
        elif hostname == "api.notifly.io" and parsed.path == "/v1/events/trigger":
            response.status_code = 201
            response._content = b'{"data":{"acknowledged":true,"status":"processed"}}'
        elif hostname in ("app.vikunja.cloud", "vikunja.example.org") and parsed.path.startswith("/api/v1/"):
            if parsed.path == "/api/v1/projects":
                response._content = b'[{"id":21,"title":"Production [Alerts]","identifier":"alerts"}]'
            elif parsed.path == "/api/v1/labels":
                response._content = b'[]' if prepared.method == "GET" else b'{"id":9}'
            elif parsed.path.endswith("/projectusers"):
                response._content = b'[{"id":7,"username":"alex","name":"Alex Example"}]'
            elif parsed.path.endswith("/tasks") and prepared.method == "PUT":
                response._content = b'{"id":42}'
            elif parsed.path.startswith("/api/v1/tasks/") and prepared.method == "GET":
                response._content = b'{"id":123,"title":"Original title","description":"<p>Old description</p>","done":false,"priority":2}'
            else:
                response._content = b'{}'
        elif hostname == "api.vk.ru":
            response._content = {
                "/method/photos.getMessagesUploadServer": b'{"response":{"upload_url":"https://upload.example.com/vk/photo"}}',
                "/method/docs.getMessagesUploadServer": b'{"response":{"upload_url":"https://upload.example.com/vk/file"}}',
                "/method/photos.saveMessagesPhoto": b'{"response":[{"owner_id":1,"id":42,"access_key":"demo"}]}',
                "/method/docs.save": b'{"response":{"doc":{"owner_id":1,"id":43}}}',
            }.get(parsed.path, b'{"response":111}')
        elif hostname == "upload.example.com" and parsed.path == "/vk/photo":
            response._content = b'{"photo":"[123]","server":7,"hash":"hash123"}'
        elif hostname == "upload.example.com" and parsed.path == "/vk/file":
            response._content = b'{"file":"file123"}'
        elif hostname == "gate.whapi.cloud" and parsed.path.startswith("/messages/"):
            response._content = b'{"sent":true}'
        elif hostname.endswith(".max.ru") and parsed.path == "/uploads":
            response._content = b'{"url":"https://upload.max.ru/upload/demo","token":"token123"}'
        elif hostname == "wirepusher.com" and parsed.path == "/send":
            targets = parse_qs(body_text)["id"][0].split(",")
            response._content = json.dumps({"results": dict.fromkeys(targets, "success")}).encode("utf-8")
        elif hostname == "www.taskade.com" and prepared.method == "POST" and parsed.path.endswith("/tasks/"):
            response._content = b'{"ok":true,"item":[{"id":"task123"}]}'
        elif hostname == "api.simplepu.sh" and parsed.path == "/v1/user":
            response._content = b'{"passwordSalt":"account-salt"}'
        elif hostname == "api.simplepu.sh" and parsed.path == "/v1/org/integration/keys":
            response._content = b'{"scopes":["send"],"enabled":true,"adminPubkeyB64":"AerU8GDWMVAxAcpQ88ahb7m9EYA4tcfGPXJC9BCq5FI=","wrappedKeys":[{"version":1,"blob":"AAECAwQFBgcICQoLDA0ODxAREhMUFRYXWxla8h7qzwxygjDwKeivC0WidcuECuOTsRO4F9p1yETzfCJfL2TJjk9J12Rabt9U"}]}'
        elif hostname == "api.simplepu.sh" and parsed.path == "/v1/tasks/json":
            files = json.loads(body_text).get("files", [])
            response._content = json.dumps({"attachments":[{"id":"attachment-"+str(i+1)} for i in range(len(files))]}).encode()
        elif hostname == "api.simplepu.sh" and parsed.path.endswith("/upload-url"):
            attachment_id = parsed.path.split("/")[-2]
            response._content = json.dumps({"presignedPutUrl":"https://upload.simplepu.sh/"+attachment_id}).encode()
        elif hostname == "api.github.com" and parsed.path == "/graphql":
            response._content = b'{"data":{"repository":{"id":"repo-id","discussion":{"id":"discussion-id"},"discussionCategories":{"nodes":[{"id":"general-id","name":"General","slug":"general"},{"id":"ideas-id","name":"Ideas","slug":"ideas"}]}}}}'
        elif hostname == "api.mobilemessage.com.au":
            messages = json.loads(body_text).get("messages", [])
            response._content = json.dumps({"status":"complete","results":[{"status":"success"} for _ in messages]}).encode("utf-8")
        elif hostname == "api.lfg.gm":
            response._content = b'{"fired":true,"devices":2}'
        elif hostname in ("api.wpush.cn", "sctapi.ftqq.com") or hostname.endswith((".push.ft07.com", ".max.ft07.com")):
            response._content = b'{"code":0}'
        elif hostname == "files.slack.com" and parsed.path.startswith("/upload/"):
            response._content = b"OK - 70"
        elif hostname in ("sendpulse.com", "api.sendpulse.com") and parsed.path == "/oauth/access_token":
            response._content = b'{"access_token":"token","expires_in":3600}'
        elif hostname in ("reddit.com", "www.reddit.com") and parsed.path == "/api/v1/access_token":
            response._content = b'{"access_token":"token","expires_in":3600}'
        elif parsed.netloc == "oauth2.googleapis.com" and parsed.path == "/token":
            response._content = b'{"access_token":"token","expires_in":3600}'
        elif parsed.netloc == "login.microsoftonline.com" and parsed.path.endswith(
            "/oauth2/v2.0/token"
        ):
            response._content = b'{"access_token":"token","expires_in":3600}'
        elif parsed.netloc == "graph.microsoft.com" and parsed.path.endswith(
            "/attachments/createUploadSession"
        ):
            response._content = (
                b'{"uploadUrl":"https://upload.example.com/session123"}'
            )
        elif (
            parsed.netloc == "graph.microsoft.com"
            and parsed.path.endswith("/messages")
            and method.upper() == "POST"
        ):
            # A draft, which the caller needs an id from before it can attach
            # anything to it.
            response._content = b'{"id":"draft123"}'
        elif parsed.netloc == "upload.example.com":
            response._content = b"{}"
        elif parsed.netloc == "graph.microsoft.com" and parsed.path.startswith(
            "/v1.0/users/"
        ):
            response._content = (
                b'{"mail":"user@example.com","userPrincipalName":"user@example.com",'
                b'"displayName":"Apprise"}'
            )
        elif parsed.netloc == "public.api.bsky.app" and parsed.path.endswith(
            "/xrpc/com.atproto.identity.resolveHandle"
        ):
            response._content = b'{"did":"did:plc:123"}'
        elif parsed.netloc == "plc.directory" and parsed.path.startswith("/did:plc:"):
            response._content = (
                b'{"service":[{"type":"AtprotoPersonalDataServer",'
                b'"serviceEndpoint":"https://bsky.social"}]}'
            )
        elif parsed.path.endswith("/xrpc/com.atproto.server.createSession"):
            response._content = b'{"accessJwt":"token","refreshJwt":"refresh"}'
        elif parsed.path.endswith("/xrpc/com.atproto.repo.createRecord"):
            response._content = b'{"uri":"at://example/post"}'
        elif parsed.netloc == "api.twist.com" and parsed.path.endswith("/users/login"):
            response._content = b'{"token":"token","default_workspace":12345}'
        elif parsed.netloc == "api.twitter.com" and parsed.path == "/2/users/me":
            # X API v2 wraps the user in a data object
            response._content = b'{"data":{"id":"123","username":"apprise"}}'
        elif parsed.netloc == "api.twitter.com" and parsed.path == "/2/users/by":
            names = parse_qs(parsed.query).get("usernames") or []
            names = [n for entry in names for n in entry.split(",")] or ["user"]
            response._content = json.dumps(
                {"data": [{"username": name, "id": "123"} for name in names]}
            ).encode("utf-8")
        elif parsed.netloc == "slack.com" and parsed.path == "/api/users.lookupByEmail":
            response._content = b'{"ok": true, "user": {"id": "U123"}}'
        elif parsed.netloc == "slack.com" and parsed.path == "/api/chat.postMessage":
            response._content = b'{"ok":true,"ts":"123.456","channel":"C123456"}'
        elif parsed.path.endswith("/Users/AuthenticateByName"):
            response._content = (
                b'{"AccessToken":"token","Id":"user-id","User":{"Id":"user-id"}}'
            )
        elif parsed.path == "/Sessions":
            response._content = b'[{"Id":"session-id"}]'
        elif parsed.netloc == "api.twist.com" and parsed.path.endswith("/channels/get"):
            response._content = b'[{"id":123,"name":"general","workspace_id":12345}]'
        elif parsed.netloc.startswith("sns.") and "Action=CreateTopic" in body_text:
            response._content = (
                b"<CreateTopicResponse><CreateTopicResult><TopicArn>"
                b"arn:aws:sns:us-east-1:000000000000:topic"
                b"</TopicArn></CreateTopicResult></CreateTopicResponse>"
            )
        elif "/_matrix/client/" in parsed.path and parsed.path.endswith(
            "/state/m.room.encryption"
        ):
            # Advertising encryption is what makes upstream take the E2EE path
            response._content = b'{"algorithm":"m.megolm.v1.aes-sha2"}'
        elif "/_matrix/client/" in parsed.path and parsed.path.endswith(
            "/joined_members"
        ):
            response._content = json.dumps(
                {"joined": {_MATRIX_E2EE_USER: {"display_name": "Target"}}}
            ).encode("utf-8")
        elif "/_matrix/client/" in parsed.path and parsed.path.endswith(
            "/keys/upload"
        ):
            response._content = (
                b'{"one_time_key_counts":{"signed_curve25519":50}}'
            )
        elif "/_matrix/client/" in parsed.path and parsed.path.endswith(
            "/keys/query"
        ):
            response._content = json.dumps(matrix_e2ee_device_keys()).encode(
                "utf-8"
            )
        elif "/_matrix/client/" in parsed.path and parsed.path.endswith(
            "/keys/claim"
        ):
            response._content = json.dumps(matrix_e2ee_claimed_key()).encode(
                "utf-8"
            )
        elif "/_matrix/client/" in parsed.path and "/sendToDevice/" in parsed.path:
            response._content = b"{}"
        elif parsed.path == "/.well-known/matrix/client":
            base_url = f"{parsed.scheme}://{parsed.netloc}"
            response._content = json.dumps(
                {"m.homeserver": {"base_url": base_url}}
            ).encode("utf-8")
        elif parsed.path.endswith("/_matrix/client/versions"):
            response._content = b'{"versions":["r0"]}'
        elif "/_matrix/client/" in parsed.path and parsed.path.endswith("/login"):
            host = parsed.hostname or parsed.netloc.split(":")[0]
            response._content = json.dumps(
                {
                    "access_token": "token",
                    "home_server": host,
                    "user_id": f"@user:{host}",
                    # E2EE key upload is keyed on the device the server
                    # assigns at login, so the mock must return one.
                    "device_id": "APPRISEDEVICE",
                }
            ).encode("utf-8")
        elif "/_matrix/client/" in parsed.path and parsed.path.endswith("/register"):
            host = parsed.hostname or parsed.netloc.split(":")[0]
            response._content = json.dumps(
                {
                    "access_token": "token",
                    "home_server": host,
                    "user_id": f"@user:{host}",
                    "device_id": "APPRISEDEVICE",
                }
            ).encode("utf-8")
        elif "/_matrix/client/" in parsed.path and parsed.path.endswith("/account/whoami"):
            host = parsed.hostname or parsed.netloc.split(":")[0]
            response._content = json.dumps({"user_id": f"@user:{host}", "device_id": "APPRISEDEVICE"}).encode("utf-8")
        elif "/_matrix/client/" in parsed.path and "/join/" in parsed.path:
            host = parsed.hostname or parsed.netloc.split(":")[0]
            response._content = json.dumps({"room_id": f"!room:{host}"}).encode("utf-8")
        elif "/_matrix/client/" in parsed.path and parsed.path.endswith("/createRoom"):
            host = parsed.hostname or parsed.netloc.split(":")[0]
            response._content = json.dumps(
                {"room_id": f"!room:{host}", "room_alias": f"#room:{host}"}
            ).encode("utf-8")
        elif "/_matrix/client/" in parsed.path and "/directory/room/" in parsed.path:
            host = parsed.hostname or parsed.netloc.split(":")[0]
            response._content = json.dumps({"room_id": f"!room:{host}"}).encode("utf-8")
        elif "/_matrix/client/" in parsed.path and parsed.path.endswith(
            "/joined_rooms"
        ):
            host = parsed.hostname or parsed.netloc.split(":")[0]
            response._content = json.dumps({"joined_rooms": [f"#room:{host}"]}).encode(
                "utf-8"
            )
        elif (
            "/_matrix/client/" in parsed.path
            and (
                "/send/m.room.message" in parsed.path
                # Encrypted rooms send m.room.encrypted instead, and the
                # plugin treats a send without an event_id as a failure.
                or "/send/m.room.encrypted" in parsed.path
            )
        ):
            response._content = b'{"event_id":"$event"}'
        elif "/_matrix/client/" in parsed.path and parsed.path.endswith("/logout"):
            response._content = b"{}"
        elif "/_matrix/media/" in parsed.path and parsed.path.endswith("/upload"):
            host = parsed.hostname or parsed.netloc.split(":")[0]
            response._content = json.dumps({"content_uri": f"mxc://{host}/abc"}).encode(
                "utf-8"
            )
        elif parsed.path.endswith("/api/v1/login"):
            response._content = json.dumps(
                {
                    "status": "success",
                    "data": {"authToken": "token", "userId": "user-id"},
                }
            ).encode("utf-8")
        elif parsed.path.endswith("/api/v1/logout"):
            response._content = b"{}"
        elif (
            parsed.netloc == "wxpusher.zjiecode.com"
            and parsed.path == "/api/send/message"
        ):
            response._content = b'{"code":1000,"msg":"ok"}'
        elif parsed.netloc == "www.pushplus.plus" and parsed.path in ("/send", "/batchSend"):
            response._content = b'{"code":200,"msg":"ok"}'
        elif parsed.netloc == "api2.serwersms.pl" and "/messages/" in parsed.path:
            # SerwerSMS answers 200 and reports the outcome in the body
            response._content = b'{"success":true}'
        elif parsed.netloc == "api.octopush.com" and parsed.path.endswith(
            "/sms-campaign/send"
        ):
            # Octopush answers 201 Created on success
            response.status_code = 201
            response._content = b"{}"
        elif parsed.netloc == "chatapi.viber.com" and parsed.path.endswith(
            "/send_message"
        ):
            # Viber always answers 200; status 0 in the body means success
            response._content = b'{"status":0,"status_message":"ok"}'
        elif parsed.netloc.endswith("pingram.io"):
            response._content = b'{"ok":true}'
        elif parsed.netloc == "api.sendpulse.com" and parsed.path.endswith(
            "/smtp/emails"
        ):
            response._content = b'{"result":true}'
        elif parsed.netloc == "www.pushsafer.com" and parsed.path == "/api":
            response._content = b'{"status":1,"success":"ok"}'
        elif parsed.netloc == "oauth.reddit.com" and parsed.path == "/api/submit":
            response._content = b'{"json":{"errors":[]}}'
        elif parsed.netloc == "api.simplepush.io" and parsed.path == "/send":
            response._content = b'{"status":"OK","message":"OK"}'
        elif parsed.netloc == "voip.ms" and parsed.path == "/api/v1/rest.php":
            response._content = b'{"status":"success","message":"ok"}'
        elif parsed.path.endswith("/api/message"):
            response._content = b'{"result":true}'
        elif parsed.hostname == "www.hampager.de" and parsed.path == "/calls":
            response.status_code = 201
            response._content = b'{"ok":true}'
        elif parsed.netloc == "api.pushy.me" and parsed.path == "/push":
            response._content = b'{"success":true,"id":"id","info":{"devices":1}}'
        elif parsed.path == "/jsonrpc/sms":
            response._content = b'{"result":{"status":"ok"}}'
        elif (
            parsed.netloc in ("api.opsgenie.com", "api.eu.opsgenie.com")
            and parsed.path == "/v2/alerts"
        ):
            response._content = b'{"requestId":"request"}'
        elif "/api/v4/teams/" in parsed.path and "/channels/name/" in parsed.path:
            # Mattermost bot mode resolves a channel name to an id first.
            response._content = b'{"id":"channelid123"}'
        elif parsed.path.endswith("/api/v4/posts"):
            response.status_code = 201
            response._content = b'{"id":"postid"}'
        elif parsed.netloc in (
            "platform.ringcentral.com",
            "platform.devtest.ringcentral.com",
        ):
            if parsed.path == "/restapi/oauth/token":
                response._content = (
                    b'{"access_token":"token","expires_in":3600,'
                    b'"scope":"SMS","owner_id":"owner",'
                    b'"endpoint_id":"endpoint"}'
                )
            else:
                response._content = b'{"id":"message-id"}'
        elif parsed.path == "/api/files.getUploadURLExternal":
            response._content = (
                b'{"ok":true,"file_id":"F123ABC456",'
                b'"upload_url":"https://files.slack.com/upload/v1/ABC123"}'
            )
        elif parsed.path == "/api/files.completeUploadExternal":
            response._content = (
                b'{"ok":true,"files":[{"id":"F123ABC456","title":"pixel.png"}]}'
            )
        elif parsed.path.endswith("/api/v4/files"):
            # Mattermost answers an upload with the file ids a post uses.
            response._content = b'{"file_infos":[{"id":"fileid123"}]}'
        elif parsed.netloc == "api.x.com" and parsed.path == "/2/media/upload":
            response._content = b'{"data":{"id":"1234567890","media_key":"3_1234567890"}}'
        elif parsed.path.endswith("/xrpc/com.atproto.repo.uploadBlob"):
            response._content = (
                b'{"blob":{"$type":"blob","ref":{"$link":"bafyblob123"},'
                b'"mimeType":"image/png","size":70}}'
            )
        elif parsed.path == "/api/v1/media":
            # Mastodon answers a media upload with the id a status references.
            response._content = b'{"id":"110001"}'
        elif parsed.path == "/api/v3/asset/create":
            # Kook answers a CDN upload with the URL a message references.
            response._content = (
                b'{"code":0,"data":{"url":"https://img.kookapp.cn/assets/pixel.png"}}'
            )
        elif parsed.netloc == "image.groupme.com":
            # GroupMe answers an image upload with the URL to reference.
            response._content = (
                b'{"payload":{"url":"https://i.groupme.com/pixel.png"}}'
            )
        elif "/api/v1/post/container/" in parsed.path:
            # HumHub returns the new post's id so files can be attached to it.
            response._content = b'{"id":4242}'
        elif parsed.path == "/v2/upload-request":
            # Pushbullet answers with where to put the file and where it will
            # then be readable.
            response._content = (
                b'{"file_name":"pixel.png","file_type":"image/png",'
                b'"file_url":"https://dl.pushb.com/abc/pixel.png",'
                b'"upload_url":"https://upload.pushbullet.com/upload-legacy/abc"}'
            )
        elif parsed.netloc == "qyapi.weixin.qq.com":
            # WeCom reports application errors in the body with a 200 status,
            # so both the token hop and the send need errcode 0.
            if parsed.path == "/cgi-bin/gettoken":
                response._content = (
                    b'{"errcode":0,"errmsg":"ok",'
                    b'"access_token":"token","expires_in":7200}'
                )
            else:
                response._content = b'{"errcode":0,"errmsg":"ok"}'
        elif (
            parsed.netloc == "api.atlassian.com"
            and parsed.path == "/jsm/ops/integration/v2/alerts"
        ):
            # Jira Service Management, like Opsgenie, treats a 200 with no
            # requestId in the body as a failure.
            response._content = b'{"requestId":"request"}'
        elif parsed.netloc == "www.dmc.sfr-sh.fr" and parsed.path.endswith(
            "/DmcWS/1.5.8/JsonService/MessagesUnitairesWS/addSingleCall"
        ):
            response._content = b'{"success":true}'
        else:
            response._content = b"ok"
        # The forced-failure budget is applied last: several providers set a
        # status of their own further up, and injecting earlier let those
        # overwrite the failure, which made a rejected request look accepted.
        global _FAIL_BUDGET
        if _FAIL_BUDGET > 0:
            _FAIL_BUDGET -= 1
            response.status_code = 500
            response._content = b'{"error":"parity forced failure"}'

        response.headers.setdefault("Content-Type", "text/plain")
        response.headers["Content-Length"] = str(len(response.content))
        response.url = prepared.url
        return response

    requests.sessions.Session.request = patched_request
    try:
        # Compare uploads using the same controlled icon input on both sides.
        # Provider URL assets are still compared using the existing URL mapping.
        asset_kwargs = {
            "image_path_mask": str(Path(__file__).resolve().parents[3] / "assets/themes/{THEME}/apprise-{TYPE}-{XY}{EXTENSION}")
        }
        if body_format:
            asset_kwargs["body_format"] = NotifyFormat(body_format)
        asset = AppriseAsset(**asset_kwargs)
        service = apprise.Apprise(asset=asset)
        service.add(url)
        if len(service) == 0:
            # Some providers can instantiate successfully even when add() leaves
            # the service list empty in this editable test environment. Fall
            # back to explicit instantiation so the capture path still exercises
            # the provider's normal notify flow.
            instance = apprise.Apprise.instantiate(url, asset=asset)
            if instance:
                service.servers.append(instance)

        notify_kwargs = {
            "body": body,
            "title": title,
            "notify_type": notify_type,
        }
        if attach:
            notify_kwargs["attach"] = list(attach)
        success = service.notify(**notify_kwargs)
    finally:
        requests.sessions.Session.request = original_request

    payload = {"requests": captured, "success": bool(success)}
    store_cache(cache_path, payload)
    return payload


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--url", required=True)
    parser.add_argument("--body", default="")
    parser.add_argument("--title", default="")
    parser.add_argument("--type", default="info")
    parser.add_argument("--body-format", default="")
    parser.add_argument("--attach", action="append", default=[])
    parser.add_argument(
        "--fail-first",
        type=int,
        default=0,
        help="answer this many requests with a 500 before succeeding, so a "
        "retry path is reachable",
    )
    args = parser.parse_args()

    notify_type = NotifyType.INFO
    if args.type.lower() == "success":
        notify_type = NotifyType.SUCCESS
    elif args.type.lower() == "warning":
        notify_type = NotifyType.WARNING
    elif args.type.lower() == "failure":
        notify_type = NotifyType.FAILURE

    body_format = args.body_format.strip().lower() or None
    global _FAIL_BUDGET
    _FAIL_BUDGET = max(0, args.fail_first)

    payload = capture_request(
        args.url, args.body, args.title, notify_type, body_format, args.attach
    )
    print(json.dumps(payload))


if __name__ == "__main__":
    main()
