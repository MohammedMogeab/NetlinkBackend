# Secrets

Nothing here is in git in readable form. The encrypted files are, so that
losing a laptop does not lose the deployment.

Encrypted with [SOPS](https://github.com/getsops/sops) and
[age](https://github.com/FiloSottile/age).

---

## The keys, and what losing each one costs

| Key | Purpose | If it is lost |
|---|---|---|
| `token_key` | signs access tokens | everyone is signed out once |
| `otp_key` | hashes OTP codes | codes in flight stop working |
| `code_hmac_key` | finds and verifies access codes | **no card can authenticate** |
| `code_vault_key` | decrypts codes to show the owner | **no customer can read their code** |
| `db_password` | the application's database login | reset it, nothing lost |
| `backup_repo_password` | decrypts backups | **every backup is unreadable** |

The last three are the ones that end a company rather than ruin a day.

`code_hmac_key` and `code_vault_key` are deliberately not in the database —
that is what makes a stolen dump useless, and it is also what makes losing
them unrecoverable.

`backup_repo_password` must not live only on the server it protects. If the
disk holding the key is the disk that died, the backups are decoration.

**Keep those three somewhere else as well: a password manager, and paper in
a safe. Check once a quarter that you can still read them.**

---

## Setting it up

```bash
# One key per person who deploys.
age-keygen -o ~/.config/sops/age/keys.txt
# Put the public key (age1...) in .sops.yaml
```

```bash
sops deploy/secrets/production.yaml    # opens an editor, saves encrypted
```

---

## Generating the keys

Each is 32 bytes of real randomness, as hex. Not a password, not a phrase.

```bash
openssl rand -hex 32
```

Run it once per key. Never reuse one for two purposes: a single key that
both finds a card and decrypts it means anything able to look a card up can
also read every code — and the AAA service needs the first without the
second.

---

## Deploying with them

```bash
sops -d deploy/secrets/production.yaml > /tmp/secrets.yaml
ansible-playbook -i inventory.ini app.yml -e @/tmp/secrets.yaml
shred -u /tmp/secrets.yaml
```

`shred`, not `rm`. That file holds every key in the system.

---

## Rotating

`db_password` and `otp_key` can change at any time. The cost is customers
re-requesting a code.

`token_key` signs everybody out once. Do it when there is a reason.

`code_hmac_key` and `code_vault_key` **cannot simply be changed.** Every
card's stored values are derived from them, so rotating means re-wrapping
every card in one transaction, and a partial run leaves cards that cannot
authenticate at all. Do not attempt it without a tested script and a
restore point.
