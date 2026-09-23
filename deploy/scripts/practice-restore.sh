#!/bin/bash
#
# Practice restore — proves the backup is real and current.
#
# It empties PostgreSQL's data folder before refilling it, so on the wrong
# machine it destroys the live database. The checks below exist because a
# comment in a document is not a safeguard, and this is the kind of command
# that gets pasted into the wrong terminal at the end of a long day.
#
#   sudo /opt/netlink/scripts/practice-restore.sh
#
set -euo pipefail

PG_VERSION="${PG_VERSION:-17}"
PG_DATA="/var/lib/postgresql/${PG_VERSION}/main"
STANZA="${STANZA:-netlink}"

red()   { printf '\033[31m%s\033[0m\n' "$*"; }
green() { printf '\033[32m%s\033[0m\n' "$*"; }

refuse() {
    red "REFUSING TO RUN"
    red ""
    red "$1"
    red ""
    red "This script empties ${PG_DATA}. On production that is the live"
    red "database. Run it on a spare server or a VM."
    exit 1
}

# ─── Is this production? Three ways of asking. ───────────────────────────

# 1. An explicit marker. app.yml writes it on every real server, so this is
#    the check that catches a machine the other two miss.
if [ -f /opt/netlink/PRODUCTION ]; then
    refuse "/opt/netlink/PRODUCTION exists, so this is a production server."
fi

# 2. Only production runs the application.
if command -v docker >/dev/null 2>&1; then
    if docker ps --format '{{.Names}}' 2>/dev/null | grep -qE 'netlink-(api|aaa)|netlink.*api'; then
        refuse "The NetLink services are running here, so this is production."
    fi
fi

# 3. Only production terminates TLS for the API.
if ss -tlnp 2>/dev/null | grep -qE ':443\b'; then
    refuse "Something is serving HTTPS on this machine, so this is production."
fi

green "This does not look like production. Continuing."
echo

# ─── Say what is about to happen, and make them confirm ──────────────────

cat <<WARN
This will:
  1. stop PostgreSQL on THIS machine
  2. DELETE everything in ${PG_DATA}
  3. restore the backup from the Storage Box over it

Host: $(hostname)
Data: ${PG_DATA}

WARN

read -r -p "Type the hostname of this machine to continue: " typed
if [ "$typed" != "$(hostname)" ]; then
    refuse "That is not this machine's hostname. Nothing was changed."
fi

# ─── Is there anything to restore? ───────────────────────────────────────

echo
echo "== what the repository holds =="
sudo -u postgres pgbackrest --stanza="${STANZA}" info

# ─── Restore ─────────────────────────────────────────────────────────────

echo
echo "== stopping PostgreSQL =="
systemctl stop postgresql

echo "== emptying ${PG_DATA} =="
sudo -u postgres find "${PG_DATA}" -mindepth 1 -delete

echo "== restoring =="
sudo -u postgres pgbackrest --stanza="${STANZA}" restore

echo "== starting, and replaying the write-ahead log =="
systemctl start postgresql

for i in $(seq 1 60); do
    if sudo -u postgres pg_isready -q; then break; fi
    sleep 2
done
sudo -u postgres pg_isready || refuse "PostgreSQL did not come back up."

# ─── The actual test ─────────────────────────────────────────────────────

echo
echo "== what came back =="
sudo -u postgres psql -d netlink -x -c "
  SELECT (SELECT count(*) FROM users)        AS users,
         (SELECT count(*) FROM cards)        AS cards,
         (SELECT count(*) FROM orders)       AS orders,
         (SELECT max(created_at) FROM users) AS newest_account,
         (SELECT max(created_at) FROM orders) AS newest_order;"

echo
# The counts only prove rows exist. Freshness is the test: a backup with
# 8,000 users that stopped three months ago looks perfectly healthy by count.
AGE_DAYS=$(sudo -u postgres psql -d netlink -tAc "
  SELECT COALESCE(EXTRACT(DAY FROM now() - max(created_at))::int, 9999)
  FROM users;")

echo "Newest account is ${AGE_DAYS} day(s) old."

if [ "$AGE_DAYS" -gt 2 ]; then
    red ""
    red "The newest account in the backup is ${AGE_DAYS} days old."
    red "If the platform has had signups since then, the backup has been"
    red "broken for ${AGE_DAYS} days and nobody noticed. Investigate before"
    red "treating this as a passed test."
    exit 2
fi

green ""
green "Restore succeeded and the data is current."
green "Record today's date as the last verified restore."
