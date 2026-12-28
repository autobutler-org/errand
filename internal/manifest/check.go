package manifest

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Problem is one mistake in a manifest.
type Problem struct {
	Line int
	// Path says where in the manifest it is, such as jobs.test.memory.
	Path string
	// Text says what is wrong and what to write instead.
	Text string
}

// String is the line, the path and the text, separated by colons.
func (p Problem) String() string {
	if p.Path == "" {
		return fmt.Sprintf("%d: %s", p.Line, p.Text)
	}
	return fmt.Sprintf("%d: %s: %s", p.Line, p.Path, p.Text)
}

// Check returns every problem of a manifest in YAML or JSON, in the order of
// their lines.
func Check(data []byte) []Problem {
	root, problem := parse(data)
	if problem != nil {
		return []Problem{*problem}
	}
	c := &checker{}
	c.value(root, Schema(), "", root.Line)
	c.needs(root)
	slices.SortStableFunc(c.problems, func(a, b Problem) int { return cmp.Compare(a.Line, b.Line) })
	return c.problems
}

// jsonEscapes matches the two escapes of JSON that the YAML parser does not know:
// \/ and a character written as two \u escapes, as Python does with emoji. Any
// other escape matches too, so that the second half of an escaped backslash does
// not start a match.
var jsonEscapes = regexp.MustCompile(`\\u[dD][89abAB][0-9a-fA-F]{2}\\u[dD][c-fC-F][0-9a-fA-F]{2}|\\.`)

// parse reads the one document in data.
func parse(data []byte) (*yaml.Node, *Problem) {
	if json.Valid(data) {
		data = jsonEscapes.ReplaceAllFunc(data, func(escape []byte) []byte {
			if string(escape) == `\/` {
				return escape[1:]
			}
			var char string
			if len(escape) == 2 || json.Unmarshal([]byte(`"`+string(escape)+`"`), &char) != nil {
				return escape
			}
			return []byte(char)
		})
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document, second yaml.Node
	switch err := decoder.Decode(&document); {
	case errors.Is(err, io.EOF):
		return nil, &Problem{Line: 1, Text: "the manifest is empty; write at least one job under jobs:"}
	case err != nil:
		return nil, syntaxProblem(err)
	}
	switch err := decoder.Decode(&second); {
	case err == nil:
		return nil, &Problem{Line: second.Line, Text: "a second manifest starts here; put it in a file of its own"}
	case !errors.Is(err, io.EOF):
		return nil, syntaxProblem(err)
	}
	// This finds an alias inside its own anchor, and aliases that multiply into
	// something huge. Either would keep the checker busy forever. A key that is
	// there twice is a TypeError, and the checker says more about it.
	var all any
	var typeError *yaml.TypeError
	if err := document.Decode(&all); err != nil && !errors.As(err, &typeError) {
		return nil, syntaxProblem(err)
	}
	return document.Content[0], nil
}

var yamlLine = regexp.MustCompile(`^yaml: (?:line (\d+): )?`)

// syntaxProblem explains an error of the YAML parser.
func syntaxProblem(err error) *Problem {
	text := err.Error()
	line := 1
	if match := yamlLine.FindStringSubmatch(text); match != nil {
		text = text[len(match[0]):]
		if n, err := strconv.Atoi(match[1]); err == nil {
			line = n
		}
	}
	switch {
	case strings.Contains(text, "alphabetic or numeric"), strings.Contains(text, "unknown anchor"):
		text += "; put quotes around text that starts with * or &"
	case strings.Contains(text, "cannot start any token"):
		text += "; indent with spaces and not tabs, and put quotes around text that starts with @, ` or %"
	case strings.Contains(text, "mapping values are not allowed"):
		text += `; put quotes around text that contains ": ", or write it after |`
	case strings.Contains(text, "contains itself"), strings.Contains(text, "excessive aliasing"):
		text += "; write the value out instead of using an alias"
	default:
		text += "; check the indentation, the quotes and the brackets here"
	}
	return &Problem{Line: line, Text: text}
}

type checker struct{ problems []Problem }

func (c *checker) report(line int, path, format string, args ...any) {
	c.problems = append(c.problems, Problem{Line: line, Path: path, Text: fmt.Sprintf(format, args...)})
}

// value checks n against the schema. The key it belongs to is on line.
func (c *checker) value(n *yaml.Node, s *Node, path string, line int) {
	n = resolve(n)
	if n.ShortTag() == "!!null" {
		c.report(line, path, "has no value; write %s", wanted(n, s))
		return
	}
	for _, option := range s.AnyOf {
		if hasType(n, option.Type) {
			c.value(n, option, path, line)
			return
		}
	}
	if !hasType(n, s.Type) {
		c.report(n.Line, path, "cannot use %s; %s", show(n), instead(n, s))
		return
	}
	switch s.Type {
	case "object":
		c.object(n, s, path, line)
	case "array":
		if len(n.Content) < s.MinItems {
			c.report(line, path, "is empty; write at least one entry")
		}
		for _, item := range n.Content {
			c.value(item, s.Items, path, item.Line)
		}
	default:
		if !allowed(n.Value, s) {
			c.report(n.Line, path, "cannot use %s; %s", show(n), instead(n, s))
		}
	}
}

func (c *checker) object(n *yaml.Node, s *Node, path string, line int) {
	seen := map[string]int{}
	guesses := map[string]bool{}
	for key, value := range entries(n) {
		name := key.Value
		first, double := seen[name]
		property, known := s.Properties[name]
		switch {
		case key.Kind != yaml.ScalarNode:
			c.report(key.Line, path, "cannot use %s as a name; write text", show(key))
		case double:
			c.report(key.Line, path, "%q is already on line %d; rename or remove one of them", name, first)
		case known:
			c.value(value, property, join(path, name), key.Line)
		case path == "defaults" && name == "steps":
			c.report(key.Line, path, "steps cannot be a default; write them in each job")
		case s.Properties != nil:
			guess := closest(name, slices.Sorted(maps.Keys(s.Properties)))
			guesses[guess] = true
			c.report(key.Line, path, "unknown key %q; did you mean %q?", name, guess)
		case s.Names != nil && !allowed(name, s.Names):
			c.report(key.Line, path, "cannot use the name %q; write %s", name, s.Names.want)
		default:
			c.value(value, s.Values, join(path, name), key.Line)
		}
		if !double {
			seen[name] = key.Line
		}
	}
	for _, name := range s.Required {
		// A misspelled key is one mistake and not two.
		if seen[name] == 0 && !guesses[name] {
			c.report(line, path, "the key %q is missing", name)
		}
	}
	if s.MaxProperties > 0 && len(seen) != s.MaxProperties {
		c.report(line, path, "has %d keys; write exactly one", len(seen))
	}
}

// needs finds jobs that do not exist and jobs that wait for each other.
func (c *checker) needs(root *yaml.Node) {
	type need struct {
		name string
		line int
		path string
	}
	read := func(owner *yaml.Node, path string) ([]need, bool) {
		list := child(owner, "needs")
		if list == nil {
			return nil, false
		}
		var all []need
		if list.Kind == yaml.SequenceNode {
			for _, item := range list.Content {
				if item := resolve(item); item.Kind == yaml.ScalarNode && item.Value != "" {
					all = append(all, need{item.Value, item.Line, path + ".needs"})
				}
			}
		}
		return all, true
	}

	defaults, _ := read(child(root, "defaults"), "defaults")
	needs := map[string][]need{}
	var names []string // in the order of the file
	jobs := child(root, "jobs")
	if jobs == nil || jobs.Kind != yaml.MappingNode {
		return
	}
	for key, job := range entries(jobs) {
		if _, double := needs[key.Value]; double {
			continue
		}
		own, found := read(resolve(job), "jobs."+key.Value)
		if !found {
			own = defaults
		}
		names = append(names, key.Value)
		needs[key.Value] = own
	}

	missing := map[need]bool{} // many jobs can share one from the defaults
	const visiting, done = 1, 2
	state := map[string]int{}
	var chain []string
	var visit func(name string)
	visit = func(name string) {
		state[name] = visiting
		chain = append(chain, name)
		for _, next := range needs[name] {
			if _, exists := needs[next.name]; !exists {
				if !missing[next] {
					missing[next] = true
					c.report(next.line, next.path, "there is no job %q%s", next.name, didYouMean(next.name, names))
				}
				continue
			}
			switch state[next.name] {
			case visiting:
				circle := append(slices.Clone(chain[slices.Index(chain, next.name):]), next.name)
				links := make([]string, 0, len(circle))
				for i := range len(circle) - 1 {
					links = append(links, circle[i]+" needs "+circle[i+1])
				}
				c.report(next.line, next.path, "the jobs wait for each other: %s; remove one of these needs", strings.Join(links, ", "))
			case done:
			default:
				visit(next.name)
			}
		}
		chain = chain[:len(chain)-1]
		state[name] = done
	}
	for _, name := range names {
		if state[name] == 0 {
			visit(name)
		}
	}
}

// resolve follows an alias to what it stands for.
func resolve(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// entries are the keys and values of a mapping.
func entries(n *yaml.Node) func(yield func(key, value *yaml.Node) bool) {
	return func(yield func(key, value *yaml.Node) bool) {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if !yield(resolve(n.Content[i]), n.Content[i+1]) {
				return
			}
		}
	}
}

// child is the value of a key, or nil.
func child(n *yaml.Node, name string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for key, value := range entries(n) {
		if key.Value == name {
			return resolve(value)
		}
	}
	return nil
}

func hasType(n *yaml.Node, want string) bool {
	tag := n.ShortTag()
	switch want {
	case "object":
		return n.Kind == yaml.MappingNode
	case "array":
		return n.Kind == yaml.SequenceNode
	case "string":
		// YAML 1.2, which editors follow, has no dates.
		return n.Kind == yaml.ScalarNode && (tag == "!!str" || tag == "!!timestamp")
	case "integer":
		return tag == "!!int"
	case "number":
		return tag == "!!int" || tag == "!!float"
	}
	return false
}

// allowed says whether a value of the right type is within the schema's limits.
func allowed(value string, s *Node) bool {
	if s.Above != nil {
		number, err := strconv.ParseFloat(value, 64)
		return err == nil && number > float64(*s.Above) && !math.IsInf(number, 0)
	}
	return len(value) >= s.MinLength &&
		(s.Enum == nil || slices.Contains(s.Enum, value)) &&
		(s.Pattern == "" || regexp.MustCompile(s.Pattern).MatchString(value))
}

// show is a value as an error quotes it.
func show(n *yaml.Node) string {
	switch {
	case n.Kind == yaml.MappingNode:
		return "a map"
	case n.Kind == yaml.SequenceNode:
		return "a list"
	case hasType(n, "string"):
		return strconv.Quote(shorten(n.Value))
	}
	return shorten(n.Value)
}

func shorten(text string) string {
	const most = 60
	if runes := []rune(text); len(runes) > most {
		return string(runes[:most]) + "..."
	}
	return text
}

// instead says how to correct a value that does not fit the schema.
func instead(n *yaml.Node, s *Node) string {
	// A number or true where any text is fine.
	if n.Kind == yaml.ScalarNode && s.Type == "string" && !hasType(n, "string") && allowed(n.Value, s) {
		return fmt.Sprintf("put it in quotes: %q", n.Value)
	}
	return "write " + wanted(n, s)
}

func wanted(n *yaml.Node, s *Node) string {
	switch {
	case s.want != "" && s.Type != "array":
		return s.want
	case s.Type == "array" && n.Kind == yaml.ScalarNode && n.Value != "" && n.ShortTag() != "!!null":
		return "a list, such as [" + shorten(n.Value) + "]"
	case s.Type == "array":
		return `a list, with "- " before each entry`
	case s.Properties != nil:
		return "keys such as " + slices.Sorted(maps.Keys(s.Properties))[0] + ": under it"
	}
	return `"name: value" lines under it`
}

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func didYouMean(name string, known []string) string {
	guess := closest(name, known)
	if distance(name, guess) > len(guess)/2 {
		return "; write one of: " + strings.Join(known, ", ")
	}
	return fmt.Sprintf("; did you mean %q?", guess)
}

// closest is the known name with the fewest edits from name.
func closest(name string, known []string) string {
	return slices.MinFunc(known, func(a, b string) int {
		return cmp.Compare(distance(name, a), distance(name, b))
	})
}

// distance counts the letters to insert, delete or replace, ignoring case. Two
// swapped neighbors count once.
func distance(from, to string) int {
	a, b := []rune(strings.ToLower(from)), []rune(strings.ToLower(to))
	rows := make([][]int, len(a)+1)
	for i := range rows {
		rows[i] = make([]int, len(b)+1)
		rows[i][0] = i
	}
	for j := range b {
		rows[0][j+1] = j + 1
	}
	for i := range a {
		for j := range b {
			replace := rows[i][j]
			if a[i] != b[j] {
				replace++
			}
			best := min(rows[i][j+1]+1, rows[i+1][j]+1, replace)
			if i > 0 && j > 0 && a[i] == b[j-1] && a[i-1] == b[j] {
				best = min(best, rows[i-1][j-1]+1)
			}
			rows[i+1][j+1] = best
		}
	}
	return rows[len(a)][len(b)]
}
