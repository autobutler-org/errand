// Package manifest turns the types of the job manifest into a JSON Schema, and
// checks a manifest against that schema and against the rules a schema cannot
// express. It does not find or read files, and it runs nothing.
package manifest

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/autobutler-org/errand"
)

// Node is the part of JSON Schema that describes a manifest. Check follows the
// same nodes, so an editor and errand check cannot disagree about a key.
type Node struct {
	Draft         string           `json:"$schema,omitempty"`
	Title         string           `json:"title,omitempty"`
	Description   string           `json:"description,omitempty"`
	Type          string           `json:"type,omitempty"`
	Enum          []string         `json:"enum,omitempty"`
	Pattern       string           `json:"pattern,omitempty"`
	MinLength     int              `json:"minLength,omitempty"`
	Above         *int             `json:"exclusiveMinimum,omitempty"`
	Items         *Node            `json:"items,omitempty"`
	MinItems      int              `json:"minItems,omitempty"`
	Properties    map[string]*Node `json:"properties,omitempty"`
	Required      []string         `json:"required,omitempty"`
	MinProperties int              `json:"minProperties,omitempty"`
	MaxProperties int              `json:"maxProperties,omitempty"`
	Names         *Node            `json:"propertyNames,omitempty"`
	// Values is false for an object that has only Properties.
	Values *Node `json:"additionalProperties,omitempty"`
	// AnyOf holds nodes of different types, so the type of a value picks one.
	AnyOf []*Node `json:"anyOf,omitempty"`

	// never matches nothing. JSON Schema writes it as false.
	never bool
	// want ends the sentence "write ..." in an error.
	want string
}

// MarshalJSON writes the node, or false for the one that matches nothing.
func (n *Node) MarshalJSON() ([]byte, error) {
	if n.never {
		return []byte("false"), nil
	}
	type plain Node // without this method
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode((*plain)(n))
	return out.Bytes(), err
}

// JSON is the schema as it is published.
func JSON() []byte {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(Schema()); err != nil {
		panic(err) // a tree of strings and numbers always encodes
	}
	return out.Bytes()
}

// Schema makes the schema of a manifest from the types in package errand.
func Schema() *Node {
	root := schemaOf(reflect.TypeFor[errand.Manifest](), "")
	root.Draft = "http://json-schema.org/draft-07/schema#"
	root.Title = "Errand job manifest"
	return root
}

func schemaOf(t reflect.Type, tag reflect.StructTag) *Node {
	switch t {
	case reflect.TypeFor[errand.When]():
		event := schemaOf(reflect.TypeFor[errand.Event](), "")
		event.MinProperties, event.MaxProperties = 1, 1
		change := &Node{
			Type: "string", Enum: []string{"change"},
			Description: "A pull request and each new commit of it.",
			want:        "change, push: <branch>, tag: <pattern> or schedule: <cron line>",
		}
		return &Node{Type: "array", Items: &Node{AnyOf: []*Node{change, event}, want: change.want}}
	case reflect.TypeFor[errand.Patterns]():
		one := schemaOf(reflect.TypeFor[string](), tag)
		return &Node{AnyOf: []*Node{one, {Type: "array", Items: one, MinItems: 1}}, want: one.want}
	case reflect.TypeFor[errand.Steps]():
		command := &Node{Type: "string", MinLength: 1, want: "a command, or name: command"}
		return &Node{Type: "array", MinItems: 1, Items: &Node{
			AnyOf: []*Node{command, {Type: "object", MinProperties: 1, MaxProperties: 1, Values: command}},
			want:  command.want,
		}}
	case reflect.TypeFor[errand.Env]():
		return &Node{
			Type:   "object",
			Names:  &Node{Pattern: "^[A-Za-z_][A-Za-z0-9_]*$", want: "letters, digits and _, without a digit at the start"},
			Values: &Node{Type: "string", want: "text"},
		}
	case reflect.TypeFor[errand.Defaults]():
		job := schemaOf(reflect.TypeFor[errand.Job](), "")
		delete(job.Properties, "steps")
		job.Required = nil
		return job
	}

	node := &Node{want: tag.Get("want")}
	switch t.Kind() {
	case reflect.Struct:
		node.Type = "object"
		node.Values = &Node{never: true}
		node.Properties = map[string]*Node{}
		for field := range t.Fields() {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			property := schemaOf(field.Type, field.Tag)
			property.Description = field.Tag.Get("doc")
			node.Properties[name] = property
			if field.Tag.Get("required") != "" {
				node.Required = append(node.Required, name)
			}
		}
	case reflect.Map:
		node.Type = "object"
		node.Names = &Node{
			Pattern: "^[a-z0-9]([a-z0-9-]*[a-z0-9])?$",
			want:    "lowercase letters, digits and -, without - at either end",
		}
		node.Values = schemaOf(t.Elem(), "")
	case reflect.Slice:
		node.Type = "array"
		node.Items = schemaOf(t.Elem(), tag)
	case reflect.String:
		node.Type = "string"
		node.Pattern = tag.Get("pattern")
		if enum := tag.Get("enum"); enum != "" {
			node.Enum = strings.Split(enum, ",")
		}
		if node.Pattern == "" && node.Enum == nil {
			node.MinLength = 1
		}
	case reflect.Int:
		node.Type = "integer"
		node.Above = new(int)
	case reflect.Float64:
		node.Type = "number"
		node.Above = new(int)
	default:
		panic("manifest: no schema for the type " + t.String()) // a new field; every test runs this
	}
	return node
}
