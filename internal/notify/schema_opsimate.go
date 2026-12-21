package notify

func init() {
	for _, schema := range []string{"opsimate", "opsimates"} {
		RegisterSchemaOverride(schema, func(_ *ParsedURL, values map[string]SchemaValue) {
			if _, ok := values["fullpath"]; !ok {
				values["fullpath"] = schemaValueAny(nil)
			}
		})
	}
	RegisterSchemaEntryOrdered(304, SchemaEntry{
		"attachment_support": false,
		"category":           "native",
		"details": map[string]any{
			"args": map[string]any{
				"action": map[string]any{
					"default":  "map",
					"map_to":   "action",
					"name":     "Action",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"map", "trigger", "resolve"},
				},
				"apikey": map[string]any{
					"alias_of": "apikey",
				},
				"click": map[string]any{
					"map_to":   "click",
					"name":     "Click",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"cto": map[string]any{
					"default":  4.0,
					"map_to":   "cto",
					"name":     "Socket Connect Timeout",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"dedup": map[string]any{
					"map_to":   "dedup",
					"name":     "Deduplication Key",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"emojis": map[string]any{
					"default":  false,
					"map_to":   "emojis",
					"name":     "Interpret Emojis",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"format": map[string]any{
					"default":   "text",
					"map_to":    "format",
					"name":      "Notify Format",
					"private":   false,
					"required":  false,
					"supported": []any{"text"},
					"type":      "choice:string",
					"values":    []any{"html", "markdown", "text"},
				},
				"overflow": map[string]any{
					"default":  "upstream",
					"map_to":   "overflow",
					"name":     "Overflow Mode",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"split", "truncate", "upstream"},
				},
				"rto": map[string]any{
					"default":  4.0,
					"map_to":   "rto",
					"name":     "Socket Read Timeout",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"severity": map[string]any{
					"map_to":   "severity",
					"name":     "Severity",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"info", "warning", "critical"},
				},
				"store": map[string]any{
					"default":  true,
					"map_to":   "store",
					"name":     "Persistent Storage",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"token": map[string]any{
					"alias_of": "apikey",
				},
				"tz": map[string]any{
					"default":  nil,
					"map_to":   "tz",
					"name":     "Timezone",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"verify": map[string]any{
					"default":  true,
					"map_to":   "verify",
					"name":     "Verify SSL",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
			},
			"kwargs": map[string]any{
				"xtags": map[string]any{
					"map_to":   "xtags",
					"name":     "Tags",
					"prefix":   "+",
					"private":  false,
					"required": false,
					"type":     "string",
				},
			},
			"templates": []any{"{schema}://{apikey}@{host}", "{schema}://{apikey}@{host}:{port}", "{schema}://{apikey}@{host}{path}", "{schema}://{apikey}@{host}:{port}{path}"},
			"tokens": map[string]any{
				"apikey": map[string]any{
					"map_to":   "apikey",
					"name":     "API Token",
					"private":  true,
					"required": true,
					"type":     "string",
				},
				"host": map[string]any{
					"map_to":   "host",
					"name":     "Hostname",
					"private":  false,
					"required": true,
					"type":     "string",
				},
				"path": map[string]any{
					"default":  "/",
					"map_to":   "fullpath",
					"name":     "Path",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"port": map[string]any{
					"map_to":   "port",
					"max":      65535,
					"min":      1,
					"name":     "Port",
					"private":  false,
					"required": false,
					"type":     "int",
				},
				"schema": map[string]any{
					"map_to":   "schema",
					"name":     "Schema",
					"private":  false,
					"required": true,
					"type":     "choice:string",
					"values":   []any{"opsimate", "opsimates"},
				},
			},
		},
		"enabled":   true,
		"protocols": []string{"opsimate"},
		"requirements": map[string]any{
			"details":              "",
			"packages_recommended": []any{},
			"packages_required":    []any{},
		},
		"secure_protocols": []string{"opsimates"},
		"service_name":     "OpsiMate",
		"service_url":      "https://opsimate.dev/",
		"setup_url":        "https://appriseit.com/services/opsimate/",
	})
}
