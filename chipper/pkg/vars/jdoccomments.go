package vars

import "encoding/json"

// StripJSONComments takes out // and /* */ comments a robot's jdoc can carry (WallyOS up to 1.5.0
// copied one from its settings_config.json into RobotSettings, WallyOS issue 37). Only comments
// outside strings go. The text comes back as it was when it is already valid JSON, or when it
// still isn't valid JSON without its comments.
func StripJSONComments(doc string) string {
	if doc == "" || json.Valid([]byte(doc)) {
		return doc
	}
	out := make([]byte, 0, len(doc))
	inString, escaped := false, false
	for i := 0; i < len(doc); i++ {
		c := doc[i]
		if inString {
			out = append(out, c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			out = append(out, c)
			continue
		}
		if c == '/' && i+1 < len(doc) && doc[i+1] == '/' {
			for i < len(doc) && doc[i] != '\n' {
				i++
			}
			if i < len(doc) {
				out = append(out, '\n')
			}
			continue
		}
		if c == '/' && i+1 < len(doc) && doc[i+1] == '*' {
			end := i + 2
			for end+1 < len(doc) && !(doc[end] == '*' && doc[end+1] == '/') {
				end++
			}
			if end+1 >= len(doc) {
				return doc
			}
			i = end + 1
			out = append(out, ' ')
			continue
		}
		out = append(out, c)
	}
	if !json.Valid(out) {
		return doc
	}
	return string(out)
}
