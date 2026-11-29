#!/usr/bin/env python3
"""Copy only FCM settings from the root .env into the shared engine build."""
import json
from pathlib import Path
root = Path(__file__).resolve().parents[2]
values = {}
for line in (root / '.env').read_text().splitlines() if (root / '.env').exists() else []:
    line = line.strip()
    if not line or line.startswith('#'):
        continue
    key, separator, value = line.partition('=')
    if not separator:
        raise SystemExit('Invalid .env assignment')
    value = value.strip()
    if value.startswith('"'):
        value = json.loads(value)
    elif value.startswith("'") and value.endswith("'"):
        value = value[1:-1]
    values[key.strip()] = value
keys = {'project_id':'FIREBASE_PROJECT_ID','sender_id':'FCM_SENDER_ID',
        'api_key':'FCM_API_KEY','android_app_id':'FCM_ANDROID_APP_ID',
        'desktop_app_id':'FCM_DESKTOP_APP_ID','vapid_key':'FCM_VAPID_KEY',
        'client_email':'FIREBASE_CLIENT_EMAIL','private_key':'FIREBASE_PRIVATE_KEY',
        'push_endpoint':'FCM_PUSH_ENDPOINT','push_secret':'FCM_PUSH_SECRET'}
out = {k:values.get(v,'') for k,v in keys.items()}
# When using the Cloudflare Worker push backend, never embed the Firebase service-account key in client binaries.
if out['push_endpoint']:
    out['client_email'] = ''
    out['private_key'] = ''
path = root / 'new-app/bridge/firebase-config.json'
path.write_text(json.dumps(out))
path.chmod(0o600)
