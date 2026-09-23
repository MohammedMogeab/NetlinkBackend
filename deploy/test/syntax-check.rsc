# NetLink — RouterOS syntax check
#
# WHAT THIS IS FOR
#
# The provisioning tool writes settings to MikroTik routers. Those commands
# were written from documentation and have never been run on real RouterOS.
# If any of them is wrong, it would be wrong on every router at once.
#
# This script runs each command, reports OK or FAIL, and then removes
# everything it made.
#
# WHAT IT CHANGES
#
# Nothing permanently. It creates a temporary WireGuard interface, a
# temporary hotspot profile and some temporary rules, all named "nltest",
# and deletes them at the end.
#
# It does NOT touch your existing hotspot, your RADIUS settings, your
# firewall or your identity.
#
# HOW TO RUN
#
#   Winbox -> New Terminal -> paste the whole file -> Enter
#
# Then send back everything it prints.
#
# IF IT STOPS HALFWAY
#
# Run the cleanup at the bottom on its own. Everything it makes is named
# "nltest" or commented "nltest", so it is easy to find and remove.

:put ""
:put "=================================================="
:put " NetLink RouterOS syntax check"
:put "=================================================="
:put ""

:local ok 0
:local bad 0

:put ("RouterOS version: " . [/system resource get version])
:put ("Board:            " . [/system resource get board-name])
:put ""
:put "--- 1. WireGuard -----------------------------------"

:do {
    /interface/wireguard/add name=nltest-wg listen-port=13299 comment="nltest"
    :put "OK    create wireguard interface"
    :set ok ($ok + 1)
} on-error={
    :put "FAIL  create wireguard interface"
    :set bad ($bad + 1)
}

:do {
    :local pub [/interface/wireguard/get [find name=nltest-wg] public-key]
    :put ("OK    read public key (" . [:pick $pub 0 12] . "...)")
    :set ok ($ok + 1)
} on-error={
    :put "FAIL  read public key"
    :set bad ($bad + 1)
}

# The peer line is the one most likely to be wrong. Every argument matters.
:do {
    /interface/wireguard/peers/add \
        interface=nltest-wg \
        public-key="TESTKEYTESTKEYTESTKEYTESTKEYTESTKEYTESTKEY0=" \
        preshared-key="TESTPSKTESTPSKTESTPSKTESTPSKTESTPSKTESTPSK0=" \
        endpoint-address=198.51.100.1 \
        endpoint-port=51820 \
        allowed-address=10.99.99.1/32 \
        persistent-keepalive=25s \
        comment="nltest"
    :put "OK    add peer with preshared-key + keepalive"
    :set ok ($ok + 1)
} on-error={
    :put "FAIL  add peer  <-- IMPORTANT, tell me this one"
    :set bad ($bad + 1)
}

:do {
    /ip/address/add address=10.99.99.9/32 interface=nltest-wg comment="nltest"
    :put "OK    add /32 address on the tunnel"
    :set ok ($ok + 1)
} on-error={
    :put "FAIL  add /32 address"
    :set bad ($bad + 1)
}

:put ""
:put "--- 2. Firewall ------------------------------------"

:do {
    /ip/firewall/filter/add \
        chain=input in-interface=nltest-wg src-address=10.99.99.1 \
        action=accept comment="nltest"
    /ip/firewall/filter/add \
        chain=input in-interface=nltest-wg action=drop comment="nltest"
    :put "OK    accept-then-drop rules on the tunnel"
    :set ok ($ok + 1)
} on-error={
    :put "FAIL  firewall rules"
    :set bad ($bad + 1)
}

:put ""
:put "--- 3. RADIUS --------------------------------------"

# domain= and timeout= together. The report said this version has no
# separate /radius/domain path, so domain must be an argument here.
:do {
    /radius/add service=hotspot address=10.99.99.1 secret="nltest-secret" \
        timeout=3s domain="nl" comment="nltest"
    :put "OK    add radius with timeout=3s and domain="
    :set ok ($ok + 1)
} on-error={
    :put "FAIL  add radius with domain=  <-- IMPORTANT"
    :set bad ($bad + 1)

    # If domain= is not accepted, find out whether the rest is fine.
    :do {
        /radius/add service=hotspot address=10.99.99.1 secret="nltest-secret" \
            timeout=3s comment="nltest"
        :put "OK    ...but it works WITHOUT domain="
        :set ok ($ok + 1)
    } on-error={
        :put "FAIL  ...and also fails without domain="
        :set bad ($bad + 1)
    }
}

:do {
    :local t [/radius/get [find comment="nltest"] timeout]
    :put ("OK    timeout stored as: " . $t)
    :set ok ($ok + 1)
} on-error={
    :put "FAIL  read back the timeout"
    :set bad ($bad + 1)
}

:put ""
:put "--- 4. CoA (this is the one we need most) ----------"

:put ("CURRENT incoming accept = " . [/radius/incoming/get accept])
:put ("CURRENT incoming port   = " . [/radius/incoming/get port])
:put "  ^ if accept=false, you cannot disconnect any customer today"

:put ""
:put "--- 5. Hotspot profile -----------------------------"

# A TEMPORARY profile. Your real one is not touched.
:do {
    /ip/hotspot/profile/add name=nltest-prof
    :put "OK    create temporary hotspot profile"
    :set ok ($ok + 1)
} on-error={
    :put "FAIL  create temporary hotspot profile"
    :set bad ($bad + 1)
}

:do {
    /ip/hotspot/profile/set [find name=nltest-prof] \
        use-radius=yes \
        radius-accounting=yes \
        radius-interim-update=1m \
        nas-port-type=wireless-802.11 \
        login-by=http-pap \
        split-user-domain=yes
    :put "OK    login-by=http-pap + accounting + split-user-domain"
    :set ok ($ok + 1)
} on-error={
    :put "FAIL  hotspot profile settings  <-- IMPORTANT"
    :set bad ($bad + 1)
}

:do {
    :local lb [/ip/hotspot/profile/get [find name=nltest-prof] login-by]
    :put ("OK    login-by stored as: " . $lb)
    :set ok ($ok + 1)
} on-error={
    :put "FAIL  read back login-by"
    :set bad ($bad + 1)
}

:put ""
:put "--- 6. Walled garden -------------------------------"

:do {
    /ip/hotspot/walled-garden/add dst-host="api.netlink.cc" action=allow comment="nltest"
    :put "OK    walled-garden by host name"
    :set ok ($ok + 1)
} on-error={
    :put "FAIL  walled-garden by host name  <-- IMPORTANT"
    :set bad ($bad + 1)
}

:do {
    /ip/hotspot/walled-garden/ip/add dst-address=198.51.100.10/32 action=accept comment="nltest"
    :put "OK    walled-garden by address"
    :set ok ($ok + 1)
} on-error={
    :put "FAIL  walled-garden by address"
    :set bad ($bad + 1)
}

:put ""
:put "--- 7. What is on this router now ------------------"

:put ("identity          : " . [/system/identity/get name])
:put ("hotspot profiles  : " . [:len [/ip/hotspot/profile/find]])
:put ("radius servers    : " . [:len [/radius/find]])
:put ("walled garden     : " . [:len [/ip/hotspot/walled-garden/find]])
:put ("wireguard ifaces  : " . [:len [/interface/wireguard/find]])

:put ""
:put "--- 8. Cleanup -------------------------------------"

:do { /ip/hotspot/walled-garden/ip/remove [find comment="nltest"] } on-error={}
:do { /ip/hotspot/walled-garden/remove [find comment="nltest"] } on-error={}
:do { /ip/hotspot/profile/remove [find name="nltest-prof"] } on-error={}
:do { /radius/remove [find comment="nltest"] } on-error={}
:do { /ip/firewall/filter/remove [find comment="nltest"] } on-error={}
:do { /ip/address/remove [find comment="nltest"] } on-error={}
:do { /interface/wireguard/peers/remove [find comment="nltest"] } on-error={}
:do { /interface/wireguard/remove [find name="nltest-wg"] } on-error={}

:put "removed everything this script created"

:put ""
:put "=================================================="
:put (" PASSED: " . $ok . "    FAILED: " . $bad)
:put "=================================================="
:put ""
:put "Send the whole output back. The lines marked IMPORTANT"
:put "matter most - they are the settings every router needs."
:put ""
