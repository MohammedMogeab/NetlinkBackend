# NetLink — cleanup
#
# Run this if the syntax check stopped halfway and left things behind.
# It removes only what that script creates: anything named "nltest-*" or
# commented "nltest".
#
# One command per line, because the RouterOS terminal runs each pasted line
# on its own. Safe to run at any time, including on a router with nothing
# to clean up — a remove that finds nothing is not an error.

:put "=== removing anything left by the NetLink syntax check ==="

/ip/hotspot/walled-garden/ip/remove [find comment="nltest"]
/ip/hotspot/walled-garden/remove [find comment="nltest"]
/ip/hotspot/profile/remove [find name="nltest-prof"]
/radius/remove [find comment="nltest"]
/ip/firewall/filter/remove [find comment="nltest"]
/ip/address/remove [find comment="nltest"]
/interface/wireguard/peers/remove [find comment="nltest"]
/interface/wireguard/remove [find name="nltest-wg"]

:put "=== all of these should print 0 ==="
:put [:len [/radius/find comment="nltest"]]
:put [:len [/ip/firewall/filter/find comment="nltest"]]
:put [:len [/ip/hotspot/walled-garden/find comment="nltest"]]
:put [:len [/ip/address/find comment="nltest"]]
:put [:len [/interface/wireguard/find name="nltest-wg"]]

:put "=== done ==="
