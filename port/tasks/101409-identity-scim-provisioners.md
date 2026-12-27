needs: 101408 101303 101304 101306
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SCIM user/group provisioners, group-role mapper and token service
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SCIM provisioners: the user and group
provisioners, the group-role mapper and the SCIM token service. Read
`port/LARAVEL-GO-NOTES.md` §7 (durable vs in-process) first.

## PHP to read (line counts verified with `wc -l`)

- src/Services/Scim/UserProvisioner.php (318), GroupProvisioner.php (188),
  GroupRoleMapper.php (101), ScimTokenService.php (114)

About 721 lines. The mappers and filter/patch are tasks 101407-101408; the
audit log is task 101402; the auth services are tasks 101303, 101304, 101306.

## What to build

- api-go/identity/user_provisioner.go: `create(provider, in)` — creates,
  adopts (trusted provider) or revives a user; audits. `update(provider, user,
  externalId, in)` — applies SCIM changes through the auth domain services and
  model fields; audits. `delete(provider, user, externalId)` — deactivates (or
  anonymises per config `scim.delete_behaviour`), unlinks, keeps the learning
  record; audits. `assertManageable(user)` — refuses administrators/
  superadministrators.
- api-go/identity/group_provisioner.go: `create(provider, in)` — creates a
  managed group, resolves members; audits. `update(...)` — renames/re-fills;
  audits. `delete(...)` — deletes the group, not the people; audits.
  `leaveAll(provider, user)` — removes a user from all groups of the provider.
  `visibleMembers(provider, group)` — only members this provider provisioned.
- api-go/identity/group_role_mapper.go: `sync(provider, user)` — aligns the
  user's roles with the mapped groups they are in; only roles the mapping added
  are revoked; `admin` never mapped; audits grants/revocations. `resyncProvider(
  provider)` — re-syncs every provisioned user after a mapping change. Constant
  MAPPABLE = [student, tutor].
- api-go/identity/scim_token_service.go: `issue(provider, name, days)` —
  Passport personal access token of kind `scim`, scope `scim:write`, held by
  the provider's passwordless service user; at most MAX_ACTIVE = 2 active; max
  365 days; audits. `list(provider)`, `find(provider, tokenId)`, `revoke(...)`,
  `revokeAll(provider)`.

## Durable or in-process

All in-process (DB writes and token issuance); nothing is queued. Record the
classification in port/packages/identity/deviations.md.

## Contracts

Uses contracts.ModelFields for the enterprise-attribute mirroring (the
model-fields package provides it; the tests fake it until then). Uses the auth
package directly (app/auth import exception): UserService, UserGroupService,
PersonalAccessTokenService.Issue (kind "scim"), and the Group/ApiTokenMeta
models. No new contracts interface.

## Tests

Port the provisioner unit behaviour: create/adopt/revive, the delete
behaviour (deactivate vs anonymise), assertManageable refusing admins, the
group-role sync (grant/revoke, admin never mapped), and the SCIM token issue
(max two active, 365-day cap). The feature tests (ScimUsersTest, ScimGroupsTest,
ScimDiscoveryAndAuthTest) are ported in tasks 101427-101428.

## Deviations to record

- The enterprise-attribute mirroring goes through contracts.ModelFields; the
  tests fake it until the model-fields package is ported.