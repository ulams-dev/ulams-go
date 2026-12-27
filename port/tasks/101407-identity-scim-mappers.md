needs: 101406
gate: port/gates/go.sh identity
mode: yolo
commit: feat(identity): port the SCIM mappers, error type, schemas, directory and presenter
---
Follow the skill `.agents/skills/porting-ulams-package/SKILL.md`.

Port the `identity` package's SCIM value types: the SCIM error type, the
discovery schema documents, the directory queries, the presenter and the user
and group mappers. These are pure data-mapping services with no routes.

## PHP to read (line counts verified with `wc -l`)

- src/Services/Scim/ScimError.php (83), Schemas.php (147),
  ScimDirectory.php (71), ScimPresenter.php (42), UserMapper.php (240),
  GroupMapper.php (87)

About 670 lines. The models are task 101401; the audit log is task 101402.

## What to build

- api-go/identity/scim_error.go: the SCIM error type with static constructors
  invalidFilter, invalidSyntax, invalidPath, invalidValue, noTarget, mutability,
  uniqueness, tooMany, notFound, forbidden, preconditionFailed; `toArray()`.
  Carries status, scimType and headers; renders as `application/scim+json`.
- api-go/identity/scim_schemas.go: serviceProviderConfig(base, docs),
  resourceTypes(base), schemas(base); the URN constants for User, Enterprise,
  Group, ListResponse, SearchRequest, ServiceProviderConfig, ResourceType,
  Schema.
- api-go/identity/scim_directory.go: users(provider)/groups(provider) — only
  the resources this provider provisioned (join on identity_external_ids,
  deleted_at null); user(provider, id)/group(...)/external(...) — 404 when not
  provisioned.
- api-go/identity/scim_presenter.go: user(provider, user, externalId, base)/
  group(...).
- api-go/identity/user_mapper.go: parse(doc, requireSchema), toScim(user,
  externalId, base, groups, manager), version, sorted, string, boolean.
  Constants ENTERPRISE_ATTRIBUTES, FIELD_MAP (enterprise attribute → model
  field).
- api-go/identity/group_mapper.go: parse(doc, requireSchema), toScim(group,
  externalId, base, members). Constant MAX_MEMBERS = 10000.

## JSON shapes

The SCIM user/group representations follow RFC 7643: schemas URNs, id,
userName, name (formatted, givenName, familyName), emails, active, groups,
meta, Enterprise User URN attributes. Match the PHP field names exactly (read
the mappers).

## Contracts

UserProvisioner's enterprise-attribute mirroring uses contracts.ModelFields
(task 101409); the mappers themselves read the auth User/Group models directly
(app/auth import exception). No new contracts interface here.

## Tests

Port the mapper unit behaviour: UserMapper.parse/toScim round-trip, the
enterprise attribute map, GroupMapper.parse/toScim, and the ScimError
constructors' status/scimType. The feature tests (ScimUsersTest,
ScimGroupsTest) are ported in task 101428.

## Deviations to record

- The SCIM error type renders `application/scim+json`, not the compat envelope.