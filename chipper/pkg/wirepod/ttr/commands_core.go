package wirepod_ttr

// A local registry recognizes fixed commands before the HTTP voice fallback.
import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	commandMaxCommands  = 64
	commandMaxFileBytes = 1 << 20
	commandUnsupported  = "unsupported"
)

type commandEntry struct {
	Do  string `json:"do"`
	Say string `json:"say"`
}

type commandRegistry struct {
	maxChars   int
	stripChars string
	unknown    *regexp.Regexp
	patterns   []*regexp.Regexp
	ids        []string
	surfaces   map[string]map[string]commandEntry
}

type commandFile struct {
	Schema   int    `json:"schema"`
	MaxChars int    `json:"max_utterance_chars"`
	Strip    string `json:"strip_chars"`
	Unknown  string `json:"unknown_slash"`
	Commands []struct {
		ID      string `json:"id"`
		Pattern string `json:"pattern"`
	} `json:"commands"`
	Surfaces map[string]json.RawMessage `json:"surfaces"`
}

func commandAnchored(pattern string) (*regexp.Regexp, error) {
	return regexp.Compile(`(?i)^(?:` + pattern + `)$`)
}

func commandValidAction(do string) bool {
	return do == "reply" || do == "clear" || do == "status" || do == "pass"
}

// parseCommandRegistry builds a registry from the JSON bytes, or says why it cannot.
func parseCommandRegistry(raw []byte) (*commandRegistry, error) {
	var file commandFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, err
	}
	if file.Schema != 1 {
		return nil, errors.New("registry schema must be 1")
	}
	if file.MaxChars <= 0 || len(file.Commands) < 1 || len(file.Commands) > commandMaxCommands {
		return nil, errors.New("registry has no usable command list")
	}
	reg := &commandRegistry{maxChars: file.MaxChars, stripChars: file.Strip,
		surfaces: map[string]map[string]commandEntry{}}
	if file.Unknown != "" {
		unknown, err := commandAnchored(file.Unknown)
		if err != nil {
			return nil, err
		}
		reg.unknown = unknown
	}
	seen := map[string]bool{commandUnsupported: true}
	for _, command := range file.Commands {
		pattern, err := commandAnchored(command.Pattern)
		if err != nil {
			return nil, err
		}
		if command.ID == "" || seen[command.ID] || command.Pattern == "" {
			return nil, errors.New("invalid or duplicate command")
		}
		seen[command.ID] = true
		reg.patterns = append(reg.patterns, pattern)
		reg.ids = append(reg.ids, command.ID)
	}
	for name, rawTable := range file.Surfaces {
		if strings.HasPrefix(name, "_") {
			continue
		}
		table := map[string]commandEntry{}
		if err := json.Unmarshal(rawTable, &table); err != nil {
			return nil, err
		}
		for _, id := range append(append([]string{}, reg.ids...), commandUnsupported) {
			entry, ok := table[id]
			if !ok || !commandValidAction(entry.Do) {
				return nil, errors.New("surface " + name + " lacks a valid entry for " + id)
			}
			if (entry.Do == "reply" || entry.Do == "clear") && strings.TrimSpace(entry.Say) == "" {
				return nil, errors.New("surface " + name + " entry " + id + " needs say")
			}
		}
		reg.surfaces[name] = table
	}
	return reg, nil
}

func loadCommandRegistry(path string) (*commandRegistry, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, commandMaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > commandMaxFileBytes {
		return nil, errors.New("registry file is too large")
	}
	return parseCommandRegistry(raw)
}

func commandHasControl(text string) bool {
	for _, r := range text {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// classify returns a command id, "unsupported" for an unknown exact slash token, or "".
func (reg *commandRegistry) classify(utterance string) string {
	if utterance == "" || utf8.RuneCountInString(utterance) > reg.maxChars || commandHasControl(utterance) {
		return ""
	}
	text := strings.TrimSpace(strings.Trim(strings.TrimSpace(utterance), reg.stripChars))
	if text == "" {
		return ""
	}
	for i, pattern := range reg.patterns {
		if pattern.MatchString(text) {
			return reg.ids[i]
		}
	}
	if reg.unknown != nil && reg.unknown.MatchString(text) {
		return commandUnsupported
	}
	return ""
}

// handling returns the surface's entry for a command id; ok is false for an unknown surface or id.
func (reg *commandRegistry) handling(surface string, id string) (commandEntry, bool) {
	table, ok := reg.surfaces[surface]
	if !ok {
		return commandEntry{}, false
	}
	entry, ok := table[id]
	return entry, ok
}
