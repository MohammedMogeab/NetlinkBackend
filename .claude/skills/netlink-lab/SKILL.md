---
name: netlink-lab
description: Build and drive the NetLink test lab — a real RouterOS router in Docker with a captive portal, a customer device behind it, the Android app on an emulator, and the admin dashboard through headless Chromium. Use when testing a NetLink change end to end, reproducing a customer problem, or verifying a fix on real software rather than in a unit test.
---

# The NetLink lab

Everything here was worked out the hard way on 28–29 November 2026. Each
section says what works, and the traps say what looked like it should work
and did not. The traps are the valuable part — most of them cost an hour.

The lab exists because unit tests could not find any of the five bugs the
owner's friends found in one evening. Every one was a thing half-built,
where the missing half is invisible until a real person walks into it.

---

## 1. A real RouterOS router, in Docker

```bash
docker network create --subnet 192.168.88.0/24 netlink-lan

docker run -d --name netlink-ros \
  -p 2222:22 -p 8728:8728 \
  --cap-add NET_ADMIN --device /dev/net/tun \
  evilfreelancer/docker-routeros:latest

docker network connect netlink-lan netlink-ros
docker restart netlink-ros        # MUST restart: see trap below
```

RouterOS 7.24.7 in QEMU. Boots in about two minutes without KVM.

```bash
ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \
    -o PreferredAuthentications=password -o PubkeyAuthentication=no \
    -p 2222 admin@127.0.0.1
```

Empty password. The image downloads the CHR disk on first run.

### Traps

**The second NIC only appears if the container was restarted after the
network was attached.** The entrypoint looks for `eth1` at startup, bridges
it into QEMU, and that becomes `ether2`. Attach the network after boot and
the router sees one interface and you conclude, wrongly, that the image
cannot do a LAN side.

**Unicast will not reach the router until you change the container's MAC.**
The entrypoint copies the VM's MAC onto the container's own `eth1`, so the
bridge treats the VM's address as local and never forwards to `tap0`. DHCP
works (broadcast), everything else silently does not.

```bash
docker exec netlink-ros ip link set dev eth1 address 02:aa:bb:cc:dd:01
```

Confirm with `bridge fdb show br qemubr1` — the VM's MAC must appear on
`tap0`, not on `eth1`.

**`/dev/net/tun` gets mangled by Git Bash.** Every docker command in this
repo needs `export MSYS_NO_PATHCONV=1` or `/dev/net/tun` becomes
`C:/Program Files/Git/dev/net/tun` and `docker run` prints a usage error
with no explanation.

**Shell quoting destroys RouterOS scripts.** `ssh ... "/interface/wireguard/peers find comment=\"NetLink\""` loses the inner quotes and silently matches nothing — it reports zero peers while `print` shows one. Write the script to a `.rsc` file, `scp` it, and `/import file-name=x.rsc`. Always.

**RouterOS terminal lines are each their own script.** `:local x ...` on one
line is gone by the next. Wrap multi-line snippets in `{ }` or put them in a
file.

---

## 2. The hotspot, and a customer device behind it

The router's LAN address must not be `192.168.88.1` — Docker's bridge
already holds it.

```
/ip address add address=192.168.88.254/24 interface=ether2 comment="LAB"
/ip pool add name=hs-pool ranges=192.168.88.200-192.168.88.240
/ip dhcp-server add name=hs-dhcp interface=ether2 address-pool=hs-pool disabled=no
/ip dhcp-server network add address=192.168.88.0/24 gateway=192.168.88.254 dns-server=8.8.8.8
/ip hotspot profile add name=hsprof1 hotspot-address=192.168.88.254 login-by=http-pap
/ip hotspot add name=hs1 interface=ether2 address-pool=hs-pool profile=hsprof1 disabled=no
/ip firewall nat add chain=srcnat out-interface=ether1 action=masquerade comment="LAB"
```

The profile must be called `hsprof1` — that is what the NetLink config looks
for, and what `/ip hotspot setup` creates on a real router.

The customer:

```bash
docker run -d --name netlink-client --network netlink-lan --cap-add NET_ADMIN \
  alpine:latest sleep 36000
docker exec netlink-client sh -c 'apk add --no-cache curl'

docker exec netlink-client sh -c '
  ip addr flush dev eth0
  udhcpc -i eth0 -n -q -t 8 -T 3'
```

Then the portal behaves exactly as it does in a shop:

```bash
# any site is intercepted
docker exec netlink-client curl -s -i --max-time 20 http://93.184.216.34/
# → 302 Location: http://192.168.88.254/login?dst=...

# the code, EXACTLY as the app displays it, realm included
docker exec netlink-client sh -c 'curl -s -X POST http://192.168.88.254/login \
  --data-urlencode "username=NLxxxxxxxxx@nl" \
  --data-urlencode "password=NLxxxxxxxxx@nl" \
  --data-urlencode "dst=http://93.184.216.34/"'
```

### Traps

**The realm is not optional.** `NLxxxx` without `@nl` produces *"RADIUS
server is not responding"* — and no request is sent at all. The RADIUS client
has `domain="nl"` and the hotspot has `split-user-domain=yes`, so a username
with no domain matches no server. The server is fine; nothing was asked.

**`udhcpc -n -q` does not renew.** The lease expires after 30 minutes and
the hotspot logs the customer out with *"lost dhcp lease"*. For a long test,
run `udhcpc` without `-n -q` so it stays resident.

**Ping proves nothing from the client.** The hotspot blocks ICMP for
unauthenticated devices. Use HTTP.

---

## 3. Enrolling the lab router for real

Do not hand-write a config. Use the real flow, because that is also a test
of enrolment:

```bash
netlinkctl router add -site <site-id> -name "docker lab" \
  -nas nl-docker-lab-1 -version 7.24.7 -board CHR -out /tmp/lab.rsc -reason "..."
# paste /tmp/lab.rsc on the router
netlinkctl router confirm -id <id> -key <the router's wireguard public key>
netlinkctl router golive -id <id>
```

The server writes the WireGuard peer within a minute. Then from the router:

```
/ping 10.77.0.1 count=3
```

### Trap

**The tunnel dies behind a VPN.** The container's traffic goes QEMU NAT →
Docker → Windows host → whatever VPN is on, and the handshake stops. The
symptom is `rx=0` with `tx` climbing, and the server still naming an old
public endpoint. Disable/enable the peer does not fix it; the VPN does.

---

## 4. The Android app

```bash
export PATH="$PATH:/c/Android/platform-tools"
"$LOCALAPPDATA/Android/Sdk/emulator/emulator.exe" -avd Medium_Phone_API_36.1 -no-snapshot-save
```

The debug APK loads JavaScript from Metro, so a JS-only change needs no
rebuild. A change touching native modules does.

```bash
cd D:/workspace/NetLink
CI=1 npx expo start --dev-client --port 8088
adb install -r android/app/build/outputs/apk/debug/app-debug.apk
```

Point the app at Metro by writing its preference file — the app looks for
`10.0.2.2:8081` and Docker Desktop already owns the host's 8081:

```bash
export MSYS_NO_PATHCONV=1
printf '%s\n' "<?xml version='1.0' encoding='utf-8' standalone='yes' ?>" "<map>" \
  '    <string name="debug_http_host">10.0.2.2:8088</string>' "</map>" > prefs.xml
adb push prefs.xml /data/local/tmp/prefs.xml
adb shell "run-as cc.netlink.app cp /data/local/tmp/prefs.xml \
  /data/data/cc.netlink.app/shared_prefs/cc.netlink.app_preferences.xml"
adb shell am force-stop cc.netlink.app
adb shell monkey -p cc.netlink.app -c android.intent.category.LAUNCHER 1
```

Reading what the app stored — this is how the credential-leak fix was proved:

```bash
adb exec-out run-as cc.netlink.app cat databases/RKStorage > RK.db
python -c "import sqlite3;print(list(sqlite3.connect('RK.db').execute(
  'select key,length(value) from catalystLocalStorage')))"
```

Driving it: `adb shell input tap X Y`, `adb shell input text "..."`,
`adb exec-out screencap -p > shot.png`, then read the PNG.

### Traps

**`curl` does not exist in the emulator image** and **ping is blocked**, so
neither proves whether it has internet. Install the app and watch it.

**`$` in `adb shell input text` needs care.** Send the password in two
calls, the second `'\$\$'`, or you get an extra character.

**A stale APK fails confusingly.** `Cannot find native module
'ExponentImagePicker'` means the APK predates a native dependency — rebuild
with `cd android && ./gradlew assembleDebug`, about 8 minutes.

---

## 5. The admin dashboard, headless

When the host cannot do HTTPS (a VPN breaks TLS; `curl https://google.com`
fails too), run Chromium inside Docker, which has its own network path:

```bash
docker pull mcr.microsoft.com/playwright:v1.56.0-noble
docker run --rm -v "$PWD/pw:/work" -v "$PWD:/out" -w /work \
  mcr.microsoft.com/playwright:v1.56.0-noble \
  sh -c 'npm i playwright@1.56.0 >/dev/null 2>&1; node tour.mjs'
```

A script that logs in and reads a page:

```js
import { chromium } from 'playwright';
const b = await chromium.launch();
const p = await b.newPage({ viewport: { width: 1600, height: 1200 } });
p.on('response', r => { if (r.status() >= 400) console.log('HTTP', r.status(), r.url()); });
await p.goto('https://admin.netlinks.dev/', { waitUntil: 'networkidle' });
await p.fill('input[type="tel"], input[placeholder*="967"]', process.env.PHONE);
await p.fill('input[type="password"]', process.env.PW);
await p.click('button:has-text("دخول")');
await p.waitForTimeout(8000);
await p.goto('https://admin.netlinks.dev/packages', { waitUntil: 'networkidle' });
console.log((await p.innerText('body')).replace(/\s+/g, ' ').slice(0, 1200));
await p.screenshot({ path: '/out/page.png', fullPage: true });
```

**Checking that something renders**, which is how two half-built features
were caught — the API sent the data and the page ignored it:

```js
const imgs = await p.$$eval('img', is => is.map(i => (i.src || '').slice(0, 40)));
console.log(imgs.some(s => s.startsWith('data:image/jpeg')) ? 'RENDERED' : 'NOT RENDERED');
```

### Traps

**Do not click every button to expand sections.** A loop over all `button`
elements hits "sign out" and the next read returns an empty page. Target the
specific headings.

**Playwright cannot install its browser behind a broken-TLS VPN.** That is
why it runs in Docker. Docker's own network works when the host's does not.

---

## 6. Testing against the server

Shell in, and note that local `sudo` in WSL hangs waiting for a password —
always `sudo -n` on the remote:

```bash
wsl.exe -d Ubuntu -e bash -c 'timeout 60 ssh -o ConnectTimeout=10 -o BatchMode=yes \
  -i ~/.ssh/hetzner mohammedmogeab@100.111.51.51 "bash -s"' < script.sh
```

**A real RADIUS decision, without a router:**

```bash
curl -s -X POST http://127.0.0.1:8090/radius/authorize -H 'Content-Type: application/json' \
  -d '{"User-Name":"NLxxxx","User-Password":"NLxxxx","NAS-Identifier":"nl-docker-lab-1",
       "NAS-IP-Address":"10.77.0.9","Calling-Station-Id":"AA:BB:CC:DD:EE:01",
       "Called-Station-Id":"netlink"}'
```

200 with attributes is an accept; 401 is a reject and the reason is in
`docker logs netlink-aaa-1`.

**Getting a real code** — the customer API returns it, so log in as a test
customer rather than trying to decrypt anything:

```bash
T=$(curl -s -X POST http://127.0.0.1:4000/v1/auth/login -H 'Content-Type: application/json' \
  -d '{"phone":"+967...","password":"..."}' | python3 -c "import sys,json;print(json.load(sys.stdin)['accessToken'])")
curl -s -H "Authorization: Bearer $T" http://127.0.0.1:4000/v1/cards
```

**A throwaway package and card**, so no live package is touched:

```
netlinkctl package add ...            # admin
POST /v1/orders  {"packageId":"...","paymentMethod":"jaib"}   # as the customer
POST /v1/orders/{id}/settle                                    # as staff/admin
GET  /v1/cards                                                 # the code
```

**Testing a background job directly.** Plant rows and watch. This proved the
session reaper in 80 seconds without any router:

```sql
INSERT INTO sessions (id, card_id, router_id, operator_id, acct_session_id,
                      started_at, last_seen_at)
VALUES (gen_random_uuid(), '<card>', '<router>', '<operator>', 'REAPTEST-FRESH',
        now() - interval '10 minutes', now() - interval '4 minutes');
```

Wait one tick, then read `terminate_cause`. Always plant **two** rows — one
that must survive and one that must be closed — or you cannot tell a working
window from a disabled job. Delete them afterwards.

**Testing a cron.** Blank the column it writes and see whether it comes back:

```sql
UPDATE routers SET last_seen_at = NULL WHERE name = 'docker lab';
-- wait 90s, read it again
```

---

## 7. Deploying, and the way it lies

```bash
wsl.exe -d Ubuntu -e bash -c '
  export PATH="$HOME/bin:$PATH" ANSIBLE_SSH_RETRIES=8 PYTHONUNBUFFERED=1
  cd /mnt/d/workspace/netlinkbackend/deploy/ansible && ./run app.yml'
```

### Traps

**GitHub saying "Deploy — success" does not mean anything was deployed.**
The deploy job only runs on `workflow_dispatch`; on a push it is *skipped*,
and a skipped job does not fail the run. Check the job list, not the run.

**Ansible pulls `latest`.** Deploying before CI has finished building ships
the previous image. Wait for both CI and Deploy to complete for your SHA.

**`web/dist/` is gitignored and copied from the working copy.** A dashboard
change that is committed, pushed and CI-green still does not ship unless
`npm run build` was run on the machine doing the deploy.

**Verify by digest, not by the recap:**

```bash
docker inspect --format='{{index .RepoDigests 0}}' \
  ghcr.io/mohammedmogeab/netlinkbackend/netlink-aaa:latest
```

**`sops` is not on PATH in a non-login shell** — `export PATH="$HOME/bin:$PATH"`
or `./run` reports it as missing.

---

## 8. Clean up

```bash
docker rm -f netlink-ros netlink-client
docker network rm netlink-lan
```

In the database: the lab router, any throwaway package, test cards and
sessions, and any test support ticket. Say what was left behind — it is real
data in a real database and the owner has to know what is his and what is
mine.
