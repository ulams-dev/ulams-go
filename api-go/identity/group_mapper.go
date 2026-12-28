package identity

import (
	"strconv"
	"strings"

	"app/auth"
)

// This file ports Ulams\Identity\Services\Scim\GroupMapper
// (api/packages/identity/src/Services/Scim/GroupMapper.php): the mapping
// between a SCIM Group document (RFC 7643 4.2) and a local group with its
// members. The PHP class carries static methods; the Go port carries
// package-level functions named after them.

// GroupParse is the Go counterpart of the GroupMapper::parse return array:
// the values a SCIM Group document carries. Members is nil when the document
// carries no members key (or a null one) and an empty list when it carries an
// empty list, the PHP null-versus-empty-array distinction the provisioner
// reads.
type GroupParse struct {
	DisplayName string
	ExternalID  *string
	Members     []string
}

// ScimParseGroup is the Go port of GroupMapper::parse: the values a SCIM
// Group document carries. doc is the decoded request body; requireSchema
// answers the PHP $requireSchema flag, which demands the document list the
// Group schema URN. The errors are the ScimError the PHP throws.
func ScimParseGroup(doc map[string]any, requireSchema bool) (*GroupParse, error) {
	if requireSchema && !scimListsSchema(doc["schemas"], ScimGroupSchema) {
		return nil, ScimInvalidSyntax("schemas must list " + ScimGroupSchema + ".")
	}

	name, err := ScimString(doc["displayName"], "displayName", 255, true)
	if err != nil {
		return nil, err
	}
	if name == nil {
		return nil, ScimInvalidValue("displayName is required.")
	}

	var members []string
	if value, ok := doc["members"]; ok && value != nil {
		// The request body decodes to the untyped list shape; the presenter
		// and the PATCH applier build the typed one (the PHP arrays carry no
		// type, is_array accepts both). Both are lists.
		var list []any
		switch typed := value.(type) {
		case []any:
			list = typed
		case []map[string]any:
			list = make([]any, 0, len(typed))
			for _, entry := range typed {
				list = append(list, entry)
			}
		default:
			return nil, ScimInvalidValue("members must be a list.")
		}
		if len(list) > ScimMaxMembers {
			return nil, ScimTooMany("At most " + strconv.Itoa(ScimMaxMembers) + " members per request.")
		}
		// The PHP deduplicates the values through the array keys and keeps
		// the first occurrence's order through array_values.
		seen := make(map[string]bool, len(list))
		members = make([]string, 0, len(list))
		for _, member := range list {
			object, ok := member.(map[string]any)
			if !ok {
				return nil, ScimInvalidValue("Every member needs a value: the id of a user of this identity provider.")
			}
			value, ok := object["value"].(string)
			if !ok || !scimIDPattern.MatchString(value) {
				return nil, ScimInvalidValue("Every member needs a value: the id of a user of this identity provider.")
			}
			if flag, ok := object["type"]; ok && flag != nil {
				text, ok := flag.(string)
				if !ok || strings.ToLower(text) != "user" {
					return nil, ScimInvalidValue("Only users can be members; nested groups are not supported.")
				}
			}
			if !seen[value] {
				seen[value] = true
				members = append(members, value)
			}
		}
	}

	externalID, err := ScimString(doc["externalId"], "externalId", 255, false)
	if err != nil {
		return nil, err
	}

	return &GroupParse{DisplayName: *name, ExternalID: externalID, Members: members}, nil
}

// GroupToScim is the Go port of GroupMapper::toScim: the SCIM representation
// of a group with the members this provider provisioned. The meta carries the
// weak ETag version over what the client can see.
func GroupToScim(group *auth.Group, ext *ExternalId, base string, members []ScimMemberRef) map[string]any {
	// The last modification: the later of the group's and the external id
	// row's updated_at (the PHP greaterThan comparison).
	last := group.UpdatedAt
	if ext.UpdatedAt.After(last) {
		last = ext.UpdatedAt
	}

	// The PHP array_filter drops the null and empty entries; the map is
	// built without them.
	resource := map[string]any{
		"schemas": []string{ScimGroupSchema},
		"id":      strconv.FormatInt(group.ID, 10),
	}
	if group.Name != "" {
		resource["displayName"] = group.Name
	}
	if ext.ExternalID != nil && *ext.ExternalID != "" {
		resource["externalId"] = *ext.ExternalID
	}
	if len(members) > 0 {
		list := make([]map[string]any, 0, len(members))
		for _, member := range members {
			id := strconv.FormatInt(member.ID, 10)
			list = append(list, map[string]any{
				"value":   id,
				"$ref":    base + "/Users/" + id,
				"type":    "User",
				"display": member.Name,
			})
		}
		resource["members"] = list
	}

	resourceMeta := map[string]any{
		"resourceType": "Group",
		"created":      scimTime(group.CreatedAt),
		"lastModified": scimTime(last),
		"location":     base + "/Groups/" + strconv.FormatInt(group.ID, 10),
	}
	resource["meta"] = resourceMeta
	resourceMeta["version"] = ScimVersion(resource)

	return resource
}