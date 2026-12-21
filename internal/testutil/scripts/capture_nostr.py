"""Drive the real Python Nostr plugin against a test-owned local relay."""
import argparse
import json

import apprise

parser = argparse.ArgumentParser()
parser.add_argument("--url", required=True)
parser.add_argument("--title", required=True)
parser.add_argument("--body", required=True)
parser.add_argument("--attach")
args = parser.parse_args()

notifier = apprise.Apprise()
print(json.dumps({
    "success": bool(notifier.add(args.url) and notifier.notify(
        body=args.body, title=args.title, attach=[args.attach] if args.attach else None,
    )),
}))
