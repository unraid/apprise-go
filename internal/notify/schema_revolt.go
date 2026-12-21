package notify

func applyRevoltSchemaOverride(target *ParsedURL, values map[string]SchemaValue) {
	mode, token, targets := revoltURLParts(target)
	if mode != "private" {
		values["host"] = schemaValueAny(nil)
	}
	values["mode"] = schemaValueString(mode)
	values["bot_token"] = schemaValueAny(nil)
	if override, ok := target.Query["bot_token"]; ok {
		values["bot_token"] = schemaValueString(override)
	} else if token != "" {
		values["bot_token"] = schemaValueString(token)
	}
	values["targets"] = schemaValueList(append([]string{}, targets...))
	values["fullpath"] = schemaValueAny(nil)
	if path := target.Query["path"]; path != "" {
		values["fullpath"] = schemaValueString(path)
	}
	if _, ok := values["link"]; !ok {
		if baseURL := baseURLFromParsed(target); baseURL != "" {
			values["link"] = schemaValueString(baseURL)
		}
	}
}

func init() {
	for _, schema := range []string{"revolt", "revolts", "stoat", "stoats"} {
		RegisterSchemaOverride(schema, applyRevoltSchemaOverride)
	}
	RegisterSchemaEntryOrdered(3, SchemaEntry{
		"attachment_support": false,
		"category":           "native",
		"details": map[string]any{
			"args": map[string]any{
				"bot_token": map[string]any{
					"alias_of": "bot_token",
				},
				"channel": map[string]any{
					"alias_of": "targets",
					"delim":    []any{",", " "},
				},
				"cto": map[string]any{
					"default":  4.0,
					"map_to":   "cto",
					"name":     "Socket Connect Timeout",
					"private":  false,
					"required": false,
					"type":     "float",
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
				"icon_url": map[string]any{
					"map_to":   "icon_url",
					"name":     "Icon URL",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"mode": map[string]any{
					"default":  "cloud",
					"map_to":   "mode",
					"name":     "Mode",
					"private":  false,
					"required": false,
					"type":     "choice:string",
					"values":   []any{"cloud", "private"},
				},
				"optional": map[string]any{
					"default":  false,
					"map_to":   "optional",
					"name":     "Optional Service",
					"private":  false,
					"required": false,
					"type":     "bool",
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
				"path": map[string]any{
					"default":  "/api/",
					"map_to":   "fullpath",
					"name":     "Path",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"redirect": map[string]any{
					"default":  true,
					"map_to":   "redirect",
					"name":     "Follow Redirects",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"retry": map[string]any{
					"default":  0,
					"map_to":   "retry",
					"max":      10,
					"min":      0,
					"name":     "Service Retry",
					"private":  false,
					"required": false,
					"type":     "int",
				},
				"rto": map[string]any{
					"default":  4.0,
					"map_to":   "rto",
					"name":     "Socket Read Timeout",
					"private":  false,
					"required": false,
					"type":     "float",
				},
				"store": map[string]any{
					"default":  true,
					"map_to":   "store",
					"name":     "Persistent Storage",
					"private":  false,
					"required": false,
					"type":     "bool",
				},
				"to": map[string]any{
					"alias_of": "targets",
					"delim":    []any{",", " "},
				},
				"tz": map[string]any{
					"default":  nil,
					"map_to":   "tz",
					"name":     "Timezone",
					"private":  false,
					"required": false,
					"type":     "string",
				},
				"url": map[string]any{
					"map_to":   "link",
					"name":     "Embed URL",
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
				"wait": map[string]any{
					"default":  0.0,
					"map_to":   "wait",
					"max":      20.0,
					"min":      0.0,
					"name":     "Inter-Retry Wait",
					"private":  false,
					"required": false,
					"type":     "float",
				},
			},
			"kwargs":    map[string]any{},
			"templates": []any{"{schema}://{bot_token}/{targets}", "{schema}://{host}/{bot_token}/{targets}", "{schema}://{host}:{port}/{bot_token}/{targets}"},
			"tokens": map[string]any{
				"bot_token": map[string]any{
					"map_to":   "bot_token",
					"name":     "Bot Token",
					"private":  true,
					"required": true,
					"type":     "string",
				},
				"host": map[string]any{
					"map_to":   "host",
					"name":     "Hostname",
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
					"values":   []any{"revolt", "revolts", "stoat", "stoats"},
				},
				"target_channel": map[string]any{
					"map_to":   "targets",
					"name":     "Channel ID",
					"private":  true,
					"regex":    []any{"^[a-z0-9_-]+$", "i"},
					"required": true,
					"type":     "string",
				},
				"targets": map[string]any{
					"delim":    []any{"/"},
					"group":    []any{"target_channel"},
					"map_to":   "targets",
					"name":     "Targets",
					"private":  false,
					"required": true,
					"type":     "list:string",
				},
			},
		},
		"enabled":   true,
		"protocols": []any{"stoat", "revolt"},
		"requirements": map[string]any{
			"details":              "",
			"packages_recommended": []any{},
			"packages_required":    []any{},
		},
		"secure_protocols": []any{"stoats", "revolts"},
		"service_name":     "Stoat",
		"service_url":      "https://stoat.chat/",
		"setup_url":        "https://appriseit.com/services/revolt/",
	})
}
