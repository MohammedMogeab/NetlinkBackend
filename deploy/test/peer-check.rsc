# NetLink — WireGuard peer check
#
# The one command the main syntax check could not prove.
#
# In the full run its line was too long for the terminal, so the echo came
# back blank and no error appeared. Absence of an error is not proof — this
# script counts the peers before and after, so the answer is a number.
#
# Paste into Winbox -> New Terminal. Removes everything it makes.

:put "=== peers before ==="
:put [:len [/interface/wireguard/peers/find]]

/interface/wireguard/add name=nltest-wg listen-port=13299 comment="nltest"

:put "=== 1. full peer line, all arguments ==="
/interface/wireguard/peers/add interface=nltest-wg public-key="TESTKEYTESTKEYTESTKEYTESTKEYTESTKEYTESTKEY0=" preshared-key="TESTPSKTESTPSKTESTPSKTESTPSKTESTPSKTESTPSK0=" endpoint-address=198.51.100.1 endpoint-port=51820 allowed-address=10.99.99.1/32 persistent-keepalive=25s comment="nltest"

:put "=== peers now (must be one more than before) ==="
:put [:len [/interface/wireguard/peers/find]]

:put "=== read every argument back ==="
:put [/interface/wireguard/peers/get [find comment="nltest"] allowed-address]
:put [/interface/wireguard/peers/get [find comment="nltest"] endpoint-address]
:put [/interface/wireguard/peers/get [find comment="nltest"] endpoint-port]
:put [/interface/wireguard/peers/get [find comment="nltest"] persistent-keepalive]
:put [/interface/wireguard/peers/get [find comment="nltest"] public-key]

:put "=== was the preshared key stored? (true = yes) ==="
:put [:len [/interface/wireguard/peers/get [find comment="nltest"] preshared-key]]

:put ""
:put "=== 2. same peer WITHOUT preshared-key ==="
:put "if the line above failed, this tells us whether preshared-key is the cause"
/interface/wireguard/peers/add interface=nltest-wg public-key="AAAAKEYAAAAKEYAAAAKEYAAAAKEYAAAAKEYAAAAKEY0=" endpoint-address=198.51.100.2 endpoint-port=51820 allowed-address=10.99.99.2/32 persistent-keepalive=25s comment="nltest2"

:put "=== peers now ==="
:put [:len [/interface/wireguard/peers/find]]

:put ""
:put "=== 3. the peer list ==="
/interface/wireguard/peers/print detail where comment~"nltest"

:put ""
:put "=== cleanup ==="
/interface/wireguard/peers/remove [find comment="nltest"]
/interface/wireguard/peers/remove [find comment="nltest2"]
/interface/wireguard/remove [find name="nltest-wg"]

:put "=== peers after cleanup (must equal the first number) ==="
:put [:len [/interface/wireguard/peers/find]]

:put "=== done ==="
