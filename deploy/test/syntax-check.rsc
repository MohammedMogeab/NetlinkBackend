# NetLink — RouterOS syntax check
#
# Paste this whole file into Winbox -> New Terminal.
#
# WHY IT IS WRITTEN LIKE THIS
#
# The RouterOS terminal runs every pasted line as its own command. A :do{}
# block spread over several lines, or a :local variable used on a later
# line, does not survive. The first version of this file used both and
# nothing in it ran.
#
# So: one command per line. No blocks, no variables, no line continuations.
#
# HOW TO READ THE OUTPUT
#
# Each command is preceded by a line saying what it is testing.
#   nothing printed after it  -> the command worked
#   an error printed after it -> tell me that error
#
# WHAT IT CHANGES
#
# Nothing permanently. Everything it creates is named "nltest" or commented
# "nltest", and the last section removes all of it. Your real hotspot,
# RADIUS, firewall and identity are not touched.

:put "=== NetLink syntax check ==="
:put ("version: " . [/system resource get version])
:put ("board:   " . [/system resource get board-name])

:put ""
:put "=== 1. WireGuard interface ==="
/interface/wireguard/add name=nltest-wg listen-port=13299 comment="nltest"

:put "=== 2. read our own public key ==="
:put [/interface/wireguard/get [find name=nltest-wg] public-key]

:put ""
:put "=== 3. add peer (THE IMPORTANT ONE) ==="
/interface/wireguard/peers/add interface=nltest-wg public-key="TESTKEYTESTKEYTESTKEYTESTKEYTESTKEYTESTKEY0=" preshared-key="TESTPSKTESTPSKTESTPSKTESTPSKTESTPSKTESTPSK0=" endpoint-address=198.51.100.1 endpoint-port=51820 allowed-address=10.99.99.1/32 persistent-keepalive=25s comment="nltest"

:put "=== 4. tunnel address /32 ==="
/ip/address/add address=10.99.99.9/32 interface=nltest-wg comment="nltest"

:put ""
:put "=== 5. firewall accept then drop ==="
/ip/firewall/filter/add chain=input in-interface=nltest-wg src-address=10.99.99.1 action=accept comment="nltest"
/ip/firewall/filter/add chain=input in-interface=nltest-wg action=drop comment="nltest"

:put ""
:put "=== 6. radius with timeout and domain (IMPORTANT) ==="
/radius/add service=hotspot address=10.99.99.1 secret="nltest-secret" timeout=3s domain="nl" comment="nltest"

:put "=== 7. read the timeout back ==="
:put [/radius/get [find comment="nltest"] timeout]

:put "=== 8. read the domain back ==="
:put [/radius/get [find comment="nltest"] domain]

:put ""
:put "=== 9. CoA, current setting ==="
:put [/radius/incoming/get accept]
:put [/radius/incoming/get port]

:put ""
:put "=== 10. temporary hotspot profile ==="
/ip/hotspot/profile/add name=nltest-prof

:put "=== 11. hotspot settings (IMPORTANT) ==="
/ip/hotspot/profile/set [find name=nltest-prof] use-radius=yes radius-accounting=yes radius-interim-update=1m nas-port-type=wireless-802.11 login-by=http-pap split-user-domain=yes

:put "=== 12. read login-by back ==="
:put [/ip/hotspot/profile/get [find name=nltest-prof] login-by]

:put "=== 13. read interim interval back ==="
:put [/ip/hotspot/profile/get [find name=nltest-prof] radius-interim-update]

:put ""
:put "=== 14. walled garden by host (IMPORTANT) ==="
/ip/hotspot/walled-garden/add dst-host="api.netlinks.dev" action=allow comment="nltest"

:put "=== 15. walled garden by address ==="
/ip/hotspot/walled-garden/ip/add dst-address=198.51.100.10/32 action=accept comment="nltest"

:put ""
:put "=== 16. what this router has ==="
:put [/system/identity/get name]
:put [:len [/ip/hotspot/profile/find]]
:put [:len [/radius/find]]
:put [:len [/ip/hotspot/walled-garden/find]]
:put [:len [/interface/wireguard/find]]

:put ""
:put "=== 17. cleanup ==="
/ip/hotspot/walled-garden/ip/remove [find comment="nltest"]
/ip/hotspot/walled-garden/remove [find comment="nltest"]
/ip/hotspot/profile/remove [find name="nltest-prof"]
/radius/remove [find comment="nltest"]
/ip/firewall/filter/remove [find comment="nltest"]
/ip/address/remove [find comment="nltest"]
/interface/wireguard/peers/remove [find comment="nltest"]
/interface/wireguard/remove [find name="nltest-wg"]

:put "=== 18. check nothing is left (all should be 0) ==="
:put [:len [/radius/find comment="nltest"]]
:put [:len [/ip/firewall/filter/find comment="nltest"]]
:put [:len [/ip/hotspot/walled-garden/find comment="nltest"]]
:put [:len [/interface/wireguard/find name="nltest-wg"]]

:put ""
:put "=== done ==="
