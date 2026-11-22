# ── NetLink configuration ──────────────────────────────────────
# Router:   R7
# Revision: 12
#
# Generated. Do not edit on the router — changes here are detected
# and reported as drift, and the next apply will overwrite them.
#
# Nothing of yours is REMOVED. Only rules tagged "NetLink" are deleted
# and rewritten, so your own firewall rules, addresses and queues
# are left exactly as they are.
#
# Two of your settings are CHANGED, because joining NetLink is what
# they are for: the hotspot profile is pointed at our RADIUS, and
# the system identity is set so sessions are credited to you.

# ── Identity ───────────────────────────────────────────────────
# This becomes NAS-Identifier on every RADIUS packet, which is how
# a session is credited to the right operator. If it is wrong, the
# money goes to the wrong person.
/system identity set name="R7"

# ── WireGuard ──────────────────────────────────────────────────
# The interface is NOT recreated here. It was made during enrolment
# and holds this router's private key, which has never left the
# device and must not be lost — losing it means enrolling again.

/interface wireguard
:if ([:len [find name="wg-netlink"]] = 0) do={
    add name="wg-netlink" listen-port=13231 comment="NetLink"
}

# The peer is our server. allowed-address is a single address, so
# this router can reach the AAA server and nothing else through the
# tunnel — not other routers, not anything behind them.
/interface wireguard peers
remove [find comment="NetLink"]
add interface="wg-netlink" \
    public-key="SERVER_PUBLIC_KEY=" \
    preshared-key="***" \
    endpoint-address=aaa.netlinks.dev \
    endpoint-port=51820 \
    allowed-address=10.77.0.1/32 \
    persistent-keepalive=25s \
    comment="NetLink"

# This router's own address inside the tunnel. A /32: one address,
# so a router can never claim a range and speak for another.
/ip address
remove [find comment="NetLink" and interface="wg-netlink"]
add address=10.77.0.9/32 interface="wg-netlink" comment="NetLink"

# ── Route to the AAA server ────────────────────────────────────
# The address above is a /32, so the router can reach nothing but
# itself without this. RouterOS does not create routes from a peer's
# allowed-address, so it has to be said explicitly.
#
# Omitting it produces a router that looks perfect and cannot
# authenticate anybody: the tunnel handshakes, the counters move, and
# every RADIUS packet is dropped for want of a route.
/ip route
remove [find comment="NetLink"]
add dst-address=10.77.0.1/32 gateway="wg-netlink" comment="NetLink"

# ── Keeping the tunnel alive ───────────────────────────────────
# WireGuard looks up endpoint-address once, when the interface
# comes up, and never tries again. A router that reboots during a
# power cut — before its DNS is ready — comes back with no tunnel
# and stays that way. The tunnel is also how we would reach it to
# fix that, so without this the next step is a car.
#
# Every five minutes: if the last handshake is older than five
# minutes, re-dial. Disabling and enabling the peer forces the
# endpoint to be looked up again.
#
# When the tunnel is healthy this reads one property and stops.
/system script
remove [find comment="NetLink"]
add name="netlink-heal" comment="NetLink" policy=read,write,test source={
    :local peer [/interface/wireguard/peers find comment="NetLink"]
    :if ([:len $peer] > 0) do={
        :local id [:pick $peer 0]

        # Broken until proved otherwise.
        #
        # The first version asked whether the handshake was old. A
        # disabled peer answers 0s, 0s is not older than 5m, so the
        # script read zero as "handshaked just now" and did nothing —
        # six scheduled runs against a tunnel that had been down for
        # twenty-five minutes, on nl-taiz-musalla-1, before anyone
        # noticed. Zero meant no information and was read as health.
        :local healthy false
        :do {
            :local hs [/interface/wireguard/peers get $id last-handshake]
            :if ($hs > 0s and $hs < 5m) do={ :set healthy true }
        } on-error={ :set healthy false }

        :if (!$healthy) do={
            /interface/wireguard/peers disable $id
            :delay 2s
            /interface/wireguard/peers enable $id
            :log warning "NetLink: tunnel silent, re-dialling the server"
        }
    }
}

# The scheduler that runs it. interval, not a start time, so it
# survives a reboot without anybody setting a clock.
/system scheduler
remove [find comment="NetLink"]
add name="netlink-heal" comment="NetLink" interval=5m \
    on-event="netlink-heal" policy=read,write,test

# ── Firewall ───────────────────────────────────────────────────
# Routers sit in shops we do not control, and physical access to one
# is realistic. If another router is compromised, it must not be
# able to reach this one.
/ip firewall filter
remove [find comment="NetLink"]
add chain=input in-interface="wg-netlink" src-address=10.77.0.1 action=accept \
    comment="NetLink"
add chain=input in-interface="wg-netlink" action=drop comment="NetLink"

# ── RADIUS ─────────────────────────────────────────────────────
# A list. Today it may hold one server. RADIUS fails over between
# servers by itself, which is why a load balancer must never be put
# in front of it, and why adding a second server later is a config
# change rather than a redesign.
#
# timeout=3s is mandatory. The server is about 150 ms away and the
# MikroTik default is 300 ms. At that margin ordinary packet loss
# makes the router give up and ask again, and the customer sees the
# login page fail even though the server answered correctly.
/radius
remove [find comment="NetLink"]
add service=hotspot address=10.77.0.1 secret="***" \
    src-address=10.77.0.9 timeout=3s \
    domain="nl" \
    comment="NetLink"

# Lets us end a live session: data finished, card disabled, code
# rotated, operator suspended. Without this, nothing we decide can
# reach a customer who is already connected.
/radius incoming set accept=yes port=3799

# ── Hotspot ────────────────────────────────────────────────────
# login-by=http-pap ONLY. Not CHAP, not cookie.
#
# CHAP needs the server to know the real code, so the code would
# have to be stored in a readable form and a copy of the database
# would be a pile of working vouchers. With PAP we store a keyed
# hash instead.
#
# PAP is safe here: the packet travels inside WireGuard and is
# protected again by the RADIUS shared secret.
#
# NetLink configures an existing hotspot; it does not create one.
# A router with no hotspot yet has no "hsprof1" profile, and an
# unguarded set would fail there with "no such item" — halfway
# through, after the tunnel and RADIUS were already written.
# Saying so is more use than failing.
/ip hotspot profile
:if ([:len [find name="hsprof1"]] = 0) do={
    :log warning "NetLink: no hotspot profile hsprof1 — run /ip hotspot setup first"
    :put "NetLink: no hotspot profile hsprof1. The tunnel and RADIUS are set up,"
    :put "NetLink: but nothing will authenticate until a hotspot exists."
    :put "NetLink: run /ip hotspot setup, then paste this script again."
} else={
    set [find name="hsprof1"] \
        use-radius=yes \
        radius-accounting=yes \
        radius-interim-update=1m \
        nas-port-type=wireless-802.11 \
        login-by=http-pap \
        split-user-domain=yes
}

# So the speed we send in Mikrotik-Rate-Limit is actually applied.
/ip hotspot user profile
:if ([:len [find name="default"]] > 0) do={
    set [find name="default"] add-mac-cookie=no
}

# ── Walled garden ──────────────────────────────────────────────
# What a customer may reach BEFORE he has paid.
#
# He opens the app precisely because he has no internet. If this
# list is wrong, customers at this site cannot buy anything — and
# the failure is silent. It looks like a bad market rather than a
# broken router.
#
# Generated from our own route table and the payment providers that
# are switched on, then tested from outside every day.
/ip hotspot walled-garden
remove [find comment="NetLink"]
add dst-host="api.netlinks.dev" action=allow comment="NetLink"
add dst-host="cdn.netlinks.dev" action=allow comment="NetLink"
add dst-host="jaib.com.ye" action=allow comment="NetLink"
add dst-host="jawali.com.ye" action=allow comment="NetLink"
add dst-host="netlinks.dev" action=allow comment="NetLink"
add dst-host="www.netlinks.dev" action=allow comment="NetLink"

# The same list by address. A host rule depends on the hotspot
# seeing the name, which does not hold for every kind of traffic.
/ip hotspot walled-garden ip
remove [find comment="NetLink"]
add dst-address=203.0.113.10/32 action=accept comment="NetLink"


:log info "NetLink: configuration revision 12 applied"
