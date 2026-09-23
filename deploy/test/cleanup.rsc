# NetLink — cleanup
#
# Run this on its own if the syntax check stopped halfway and left things
# behind. It removes only what that script creates: anything named
# "nltest-*" or commented "nltest".
#
# It is safe to run at any time, including on a router that has nothing to
# clean up.

:put "removing anything left behind by the NetLink syntax check..."

:do { /ip/hotspot/walled-garden/ip/remove [find comment="nltest"] } on-error={}
:do { /ip/hotspot/walled-garden/remove [find comment="nltest"] } on-error={}
:do { /ip/hotspot/profile/remove [find name="nltest-prof"] } on-error={}
:do { /radius/remove [find comment="nltest"] } on-error={}
:do { /ip/firewall/filter/remove [find comment="nltest"] } on-error={}
:do { /ip/address/remove [find comment="nltest"] } on-error={}
:do { /interface/wireguard/peers/remove [find comment="nltest"] } on-error={}
:do { /interface/wireguard/remove [find name="nltest-wg"] } on-error={}

:put "done"
:put ""
:put "check nothing is left:"
:put ("  radius         : " . [:len [/radius/find comment="nltest"]])
:put ("  firewall       : " . [:len [/ip/firewall/filter/find comment="nltest"]])
:put ("  walled garden  : " . [:len [/ip/hotspot/walled-garden/find comment="nltest"]])
:put ("  wireguard      : " . [:len [/interface/wireguard/find name="nltest-wg"]])
:put ""
:put "all should be 0"
