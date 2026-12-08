// Package catalog holds the user-visible text shared by the engine and channels.
package catalog

import (
	"bufio"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"reflect"
)

//go:embed messages/*.jsonl
var messages embed.FS

const (
	maxCatalogFiles  = 8
	maxCatalogSize   = 1200
	maxTemplateBytes = 16 << 10
)

// ID is a stable message key in the catalog.
type ID string

const (
	ControlHelp         ID = "help.control"
	ControlAdvancedHelp ID = "help.control-advanced"
	WorkHelp            ID = "help.work"
	WorkAdvancedHelp    ID = "help.work-advanced"
	Unavailable         ID = "help.unavailable"
	UnknownControl      ID = "help.unknown-control"
	UnknownWork         ID = "help.unknown-work"
	Compacted           ID = "status.compacted"
	PartLabel           ID = "label.part"
	FormulaAlt          ID = "label.formula-alt"
	OutboxMarker        ID = "marker.outbox"
	NewSession          ID = "label.new-session"
)

type role string

const (
	bodyRole   role = ""
	helperRole role = "helper"
	statusRole role = "status"
	labelRole  role = "label"
	footerRole role = "footer"
	noteRole   role = "note"
)

type message struct {
	ID     ID     `json:"id"`
	Text   string `json:"text"`
	Printf bool   `json:"printf"`
	Args   string `json:"args"`
	Role   role   `json:"role"`
}

// Catalog is a read-only index of the embedded messages. Initialize it once
// with New and share it across concurrent callers.
type Catalog struct {
	entries map[ID]message
}

// New loads the embedded message definitions.
func New() (*Catalog, error) {
	paths, err := fs.Glob(messages, "messages/*.jsonl")
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 || len(paths) > maxCatalogFiles {
		return nil, fmt.Errorf("catalog: invalid number of message files: %d", len(paths))
	}
	c := &Catalog{entries: make(map[ID]message)}
	for _, path := range paths {
		if err := c.load(path); err != nil {
			return nil, fmt.Errorf("catalog: %s: %w", path, err)
		}
	}
	return c, nil
}

func (c *Catalog) load(path string) error {
	file, err := messages.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	sc := bufio.NewScanner(file)
	sc.Buffer(make([]byte, 4096), maxTemplateBytes)
	for sc.Scan() {
		if len(c.entries) >= maxCatalogSize {
			return fmt.Errorf("catalog exceeds %d messages", maxCatalogSize)
		}
		var m message
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			return err
		}
		if m.ID == "" || m.Text == "" {
			return fmt.Errorf("empty ID or text for %q", m.ID)
		}
		if _, exists := c.entries[m.ID]; exists {
			return fmt.Errorf("duplicate ID %q", m.ID)
		}
		c.entries[m.ID] = m
	}
	return sc.Err()
}

// Format returns the specified text, with positional arguments in the order
// recorded in the definition. Arguments are never subject to name replacements.
func (c *Catalog) Format(id ID, args ...any) (string, error) {
	m, ok := c.entries[id]
	if !ok {
		return "", fmt.Errorf("catalog: unknown message %q", id)
	}
	return m.format(args)
}

func (m message) format(args []any) (string, error) {
	if len(args) != len(m.Args) {
		return "", fmt.Errorf("catalog: %s needs %d arguments, got %d", m.ID, len(m.Args), len(args))
	}
	if !m.Printf {
		return m.Text, nil
	}
	for i, verb := range m.Args {
		if !acceptsArgument(verb, args[i]) {
			return "", fmt.Errorf("catalog: %s argument %d for %%%c has type %T", m.ID, i+1, verb, args[i])
		}
	}
	return fmt.Sprintf(m.Text, args...), nil
}

func acceptsArgument(verb rune, value any) bool {
	if _, ok := value.(fmt.Formatter); ok || verb == 'v' {
		return true
	}
	arg := reflect.ValueOf(value)
	kind := arg.Kind()
	switch verb {
	case 's', 'q':
		return isStringArgument(arg, value)
	case 'd', 'x':
		return kind >= reflect.Int && kind <= reflect.Uintptr
	case 'f':
		return kind == reflect.Float32 || kind == reflect.Float64
	}
	return false
}

func isStringArgument(arg reflect.Value, value any) bool {
	switch arg.Kind() {
	case reflect.String:
		return true
	case reflect.Slice:
		if arg.Type().Elem().Kind() == reflect.Uint8 {
			return true
		}
	}
	switch value.(type) {
	case fmt.Stringer, error:
		return true
	}
	return false
}
