package identity

// This file ports Ulams\Identity\Services\Scim\Schemas
// (api/packages/identity/src/Services/Scim/Schemas.php): the URNs and the
// discovery documents of the SCIM server (RFC 7643 5, 6, 7 and RFC 7644 4) —
// ServiceProviderConfig, ResourceTypes and Schemas. They describe exactly
// what the server implements; attributes it ignores are not listed. The PHP
// class carries static methods and constants; the Go port carries
// package-level functions and constants named after them.

// The SCIM schema URNs, the PHP Schemas class constants.
const (
	// ScimUserSchema is the RFC 7643 core User schema (Schemas::USER).
	ScimUserSchema = "urn:ietf:params:scim:schemas:core:2.0:User"
	// ScimEnterpriseUserSchema is the RFC 7643 enterprise User extension
	// (Schemas::ENTERPRISE).
	ScimEnterpriseUserSchema = "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"
	// ScimGroupSchema is the RFC 7643 core Group schema (Schemas::GROUP).
	ScimGroupSchema = "urn:ietf:params:scim:schemas:core:2.0:Group"
	// ScimListResponseSchema is the RFC 7644 ListResponse message schema
	// (Schemas::LIST).
	ScimListResponseSchema = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	// ScimSearchRequestSchema is the RFC 7644 SearchRequest message schema
	// (Schemas::SEARCH).
	ScimSearchRequestSchema = "urn:ietf:params:scim:api:messages:2.0:SearchRequest"
	// ScimServiceProviderConfigSchema is the RFC 7644 ServiceProviderConfig
	// schema (Schemas::CONFIG).
	ScimServiceProviderConfigSchema = "urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"
	// ScimResourceTypeSchema is the RFC 7643 ResourceType schema
	// (Schemas::RESOURCE_TYPE).
	ScimResourceTypeSchema = "urn:ietf:params:scim:schemas:core:2.0:ResourceType"
	// ScimSchemaSchema is the RFC 7643 Schema schema (Schemas::SCHEMA).
	ScimSchemaSchema = "urn:ietf:params:scim:schemas:core:2.0:Schema"
)

// ScimMaxCount is the ulams_identity.scim.max_count setting the PHP
// ServiceProviderConfig publishes as filter.maxResults (a fixed 200 in the
// PHP config, not env-driven). The Go discovery builder takes no config, so
// the fixed value lives here. See port/packages/identity/deviations.md.
const ScimMaxCount = 200

// ScimServiceProviderConfig is the Go port of Schemas::serviceProviderConfig:
// the ServiceProviderConfig discovery document (RFC 7644 4). base is the SCIM
// service's base URI the meta location is built from; docs is the
// ulams_identity.scim.docs_url setting, published as documentationUri when
// set and left out when empty (the PHP array_filter drops the null).
func ScimServiceProviderConfig(base, docs string) map[string]any {
	scheme := map[string]any{
		"type":        "oauthbearertoken",
		"name":        "OAuth Bearer Token",
		"description": "A SCIM token created for this identity provider, sent as Authorization: Bearer <token>.",
		"specUri":     "https://www.rfc-editor.org/info/rfc6750",
		"primary":     true,
	}
	if docs != "" {
		scheme["documentationUri"] = docs
	}

	config := map[string]any{
		"schemas":            []string{ScimServiceProviderConfigSchema},
		"patch":              map[string]any{"supported": true},
		"bulk":               map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":             map[string]any{"supported": true, "maxResults": ScimMaxCount},
		"changePassword":     map[string]any{"supported": false},
		"sort":               map[string]any{"supported": false},
		"etag":               map[string]any{"supported": true},
		"authenticationSchemes": []map[string]any{scheme},
		"meta": map[string]any{
			"resourceType": "ServiceProviderConfig",
			"location":     base + "/ServiceProviderConfig",
		},
	}
	if docs != "" {
		config["documentationUri"] = docs
	}

	return config
}

// ScimResourceTypes is the Go port of Schemas::resourceTypes: the
// ResourceTypes discovery document (RFC 7643 6) — the two resource types the
// server implements, User and Group. base is the SCIM service's base URI.
func ScimResourceTypes(base string) []map[string]any {
	return []map[string]any{
		{
			"schemas":     []string{ScimResourceTypeSchema},
			"id":          "User",
			"name":        "User",
			"endpoint":    "/Users",
			"description": "A person with an account in this academy",
			"schema":      ScimUserSchema,
			"schemaExtensions": []map[string]any{
				{"schema": ScimEnterpriseUserSchema, "required": false},
			},
			"meta": map[string]any{
				"resourceType": "ResourceType",
				"location":     base + "/ResourceTypes/User",
			},
		},
		{
			"schemas":     []string{ScimResourceTypeSchema},
			"id":          "Group",
			"name":        "Group",
			"endpoint":    "/Groups",
			"description": "A group of users; membership gives access to what the group is enrolled in",
			"schema":      ScimGroupSchema,
			"meta": map[string]any{
				"resourceType": "ResourceType",
				"location":     base + "/ResourceTypes/Group",
			},
		},
	}
}

// scimAttr builds one attribute of a Schema document, the PHP $attr closure:
// the fixed defaults every attribute carries, with the extra entries the PHP
// call passes overriding them (the PHP `$extra + [defaults]` keeps the left
// operand's values).
func scimAttr(name, attrType, description string, extra map[string]any) map[string]any {
	attribute := map[string]any{
		"name":        name,
		"type":        attrType,
		"multiValued": false,
		"description": description,
		"required":    false,
		"caseExact":   false,
		"mutability":  "readWrite",
		"returned":    "default",
		"uniqueness":  "none",
	}
	for key, value := range extra {
		attribute[key] = value
	}

	return attribute
}

// scimSchemaMeta builds the meta of a Schema document, the PHP $meta closure.
func scimSchemaMeta(base, name string) map[string]any {
	return map[string]any{
		"resourceType": "Schema",
		"location":     base + "/Schemas/" + name,
	}
}

// ScimSchemas is the Go port of Schemas::schemas: the Schemas discovery
// document (RFC 7643 7) — the User, EnterpriseUser and Group schemas the
// server implements, with exactly the attributes it reads and writes. base
// is the SCIM service's base URI.
func ScimSchemas(base string) []map[string]any {
	return []map[string]any{
		{
			"schemas":     []string{ScimSchemaSchema},
			"id":          ScimUserSchema,
			"name":        "User",
			"description": "User account",
			"attributes": []map[string]any{
				scimAttr("userName", "string", "Unique identifier of the user for this academy, usually the e-mail address", map[string]any{
					"required": true, "uniqueness": "server",
				}),
				scimAttr("externalId", "string", "The identifier the provisioning client uses for the user", map[string]any{
					"caseExact": true,
				}),
				scimAttr("name", "complex", "The components of the user's name", map[string]any{
					"subAttributes": []map[string]any{
						scimAttr("formatted", "string", "Full name, read from givenName and familyName", map[string]any{
							"mutability": "readOnly",
						}),
						scimAttr("familyName", "string", "Family name", nil),
						scimAttr("givenName", "string", "Given name", nil),
					},
				}),
				scimAttr("displayName", "string", "Name shown for the user", nil),
				scimAttr("title", "string", "Job title", nil),
				scimAttr("emails", "complex", "E-mail address of the user (the address of the account; one is kept)", map[string]any{
					"multiValued": true,
					"subAttributes": []map[string]any{
						scimAttr("value", "string", "E-mail address", nil),
						scimAttr("type", "string", "Always work", map[string]any{
							"canonicalValues": []string{"work"},
						}),
						scimAttr("primary", "boolean", "Always true", nil),
					},
				}),
				scimAttr("active", "boolean", "False blocks sign-in and revokes every session and token; true restores access", nil),
				scimAttr("groups", "complex", "Groups of this provider the user belongs to", map[string]any{
					"multiValued": true,
					"mutability":  "readOnly",
					"subAttributes": []map[string]any{
						scimAttr("value", "string", "Id of the group", map[string]any{
							"mutability": "readOnly",
						}),
						scimAttr("$ref", "reference", "URI of the group", map[string]any{
							"mutability":     "readOnly",
							"referenceTypes": []string{"Group"},
						}),
						scimAttr("display", "string", "Name of the group", map[string]any{
							"mutability": "readOnly",
						}),
					},
				}),
			},
			"meta": scimSchemaMeta(base, "User"),
		},
		{
			"schemas":     []string{ScimSchemaSchema},
			"id":          ScimEnterpriseUserSchema,
			"name":        "EnterpriseUser",
			"description": "Enterprise User",
			"attributes": []map[string]any{
				scimAttr("employeeNumber", "string", "Employee number", nil),
				scimAttr("costCenter", "string", "Cost center", nil),
				scimAttr("organization", "string", "Organization", nil),
				scimAttr("division", "string", "Division", nil),
				scimAttr("department", "string", "Department", nil),
				scimAttr("manager", "complex", "The user's manager", map[string]any{
					"subAttributes": []map[string]any{
						scimAttr("value", "string", "Id of the manager (a user of this provider)", nil),
						scimAttr("$ref", "reference", "URI of the manager", map[string]any{
							"mutability":     "readOnly",
							"referenceTypes": []string{"User"},
						}),
						scimAttr("displayName", "string", "Name of the manager", map[string]any{
							"mutability": "readOnly",
						}),
					},
				}),
			},
			"meta": scimSchemaMeta(base, "EnterpriseUser"),
		},
		{
			"schemas":     []string{ScimSchemaSchema},
			"id":          ScimGroupSchema,
			"name":        "Group",
			"description": "Group",
			"attributes": []map[string]any{
				scimAttr("displayName", "string", "Name of the group", map[string]any{
					"required": true, "uniqueness": "server",
				}),
				scimAttr("externalId", "string", "The identifier the provisioning client uses for the group", map[string]any{
					"caseExact": true,
				}),
				scimAttr("members", "complex", "Members of the group (users of this provider; nested groups are not supported)", map[string]any{
					"multiValued": true,
					"subAttributes": []map[string]any{
						scimAttr("value", "string", "Id of the user", map[string]any{
							"mutability": "immutable",
						}),
						scimAttr("$ref", "reference", "URI of the user", map[string]any{
							"mutability": "immutable",
							"referenceTypes": []string{"User"},
						}),
						scimAttr("type", "string", "Always User", map[string]any{
							"mutability":      "immutable",
							"canonicalValues": []string{"User"},
						}),
						scimAttr("display", "string", "Name of the user", map[string]any{
							"mutability": "readOnly",
						}),
					},
				}),
			},
			"meta": scimSchemaMeta(base, "Group"),
		},
	}
}