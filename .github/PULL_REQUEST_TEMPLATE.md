## What was wrong

<!-- From the user's point of view, not "refactored X". If it fixes an issue,
     link it. -->

## How it came to be wrong

<!-- The part nobody can reconstruct in six months. Skip for a pure addition. -->

## Checks

- [ ] `make check` passes
- [ ] A test fails before this change and passes after it
- [ ] Docs updated if behaviour changed (`docs/content/docs/**`)
- [ ] `openapi.yaml` updated if the HTTP surface changed
- [ ] Money stays in integer minor units; no float in a billing path
