package docs

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/entigolabs/entigo-infralib-agent/model"
	"gopkg.in/yaml.v3"
)

const schemaDraft = "https://json-schema.org/draft/2020-12/schema"

type ConfigField struct {
	Name string
	Path string
	// Type is the field type without pointers, for slices the element type.
	Type     reflect.Type
	List     bool
	Doc      FieldDoc
	Children []ConfigField
}

type FieldDoc struct {
	Description string
	Default     any
	// DefaultText is the default as written in the default tag.
	DefaultText string
	Values      []string
	Hint        string
	// ReadmeLink is a markdown link to a README section, added only to the README because the anchor doesn't exist
	// elsewhere.
	ReadmeLink string
	Required   bool
	Deprecated bool
}

type Schema struct {
	Schema               string             `json:"$schema,omitempty"`
	Title                string             `json:"title,omitempty"`
	Type                 string             `json:"type,omitempty"`
	Description          string             `json:"description,omitempty"`
	Deprecated           bool               `json:"deprecated,omitempty"`
	Default              any                `json:"default,omitempty"`
	Enum                 []string           `json:"enum,omitempty"`
	Properties           map[string]*Schema `json:"properties,omitempty"`
	Required             []string           `json:"required,omitempty"`
	Items                *Schema            `json:"items,omitempty"`
	AdditionalProperties any                `json:"additionalProperties,omitempty"`
}

type allowedValues interface {
	AllowedValues() []string
}

// ConfigFields describes the config file fields. Descriptions are the doc comments of the model struct fields,
// defaults, type hints, required fields and README links come from the default, hint, required and readme struct tags
// and allowed values from the AllowedValues method of the field type.
func ConfigFields() ([]ConfigField, error) {
	comments, err := modelComments()
	if err != nil {
		return nil, err
	}
	return structFields(reflect.TypeFor[model.Config](), "", comments)
}

func structFields(t reflect.Type, parent string, comments map[string]string) ([]ConfigField, error) {
	var fields []ConfigField
	var errs []error
	for sf := range t.Fields() {
		name, _, _ := strings.Cut(sf.Tag.Get("yaml"), ",")
		if !sf.IsExported() || name == "-" {
			continue
		}
		path := joinPath(parent, name)
		if name == "" {
			errs = append(errs, fmt.Errorf("config field %s.%s has no yaml name", t.Name(), sf.Name))
			continue
		}
		field := ConfigField{Name: name, Path: path, Type: deref(sf.Type)}
		if field.Type.Kind() == reflect.Slice && field.Type.Elem().Kind() != reflect.Uint8 {
			field.List = true
			field.Type = deref(field.Type.Elem())
		}
		doc, err := fieldDoc(sf, field.Type, comments[t.Name()+"."+sf.Name])
		if err != nil {
			errs = append(errs, fmt.Errorf("config field %s (model.%s.%s): %w", path, t.Name(), sf.Name, err))
			continue
		}
		field.Doc = doc
		if field.Type.Kind() == reflect.Struct {
			children, err := structFields(field.Type, path, comments)
			if err != nil {
				errs = append(errs, err)
			}
			field.Children = children
		}
		fields = append(fields, field)
	}
	return fields, errors.Join(errs...)
}

func fieldDoc(sf reflect.StructField, valueType reflect.Type, comment string) (FieldDoc, error) {
	if comment == "" {
		return FieldDoc{}, errors.New("no doc comment")
	}
	doc := FieldDoc{
		Required:   sf.Tag.Get("required") == "true",
		Hint:       sf.Tag.Get("hint"),
		ReadmeLink: sf.Tag.Get("readme"),
	}
	doc.Description, doc.Deprecated = parseComment(comment)
	if values, ok := reflect.Zero(valueType).Interface().(allowedValues); ok {
		doc.Values = values.AllowedValues()
	}
	if text, ok := sf.Tag.Lookup("default"); ok {
		value := reflect.New(sf.Type)
		if err := yaml.Unmarshal([]byte(text), value.Interface()); err != nil {
			return FieldDoc{}, fmt.Errorf("default %q doesn't fit type %s: %w", text, sf.Type, err)
		}
		value = value.Elem()
		for value.Kind() == reflect.Pointer {
			value = value.Elem()
		}
		doc.Default = value.Interface()
		doc.DefaultText = text
	} else if sf.Type.Kind() == reflect.Bool {
		doc.Default = false
		doc.DefaultText = "false"
	}
	return doc, nil
}

func parseComment(comment string) (string, bool) {
	var paragraphs []string
	deprecated := false
	for _, paragraph := range strings.Split(strings.TrimSpace(comment), "\n\n") {
		paragraph = strings.Join(strings.Fields(paragraph), " ")
		if rest, ok := strings.CutPrefix(paragraph, "Deprecated:"); ok {
			deprecated = true
			paragraph = strings.TrimSpace(rest)
		}
		paragraphs = append(paragraphs, paragraph)
	}
	return strings.Join(paragraphs, " "), deprecated
}

func ConfigSchema() (*Schema, error) {
	fields, err := ConfigFields()
	if err != nil {
		return nil, err
	}
	root, err := objectSchema(fields)
	if err != nil {
		return nil, err
	}
	root.Schema = schemaDraft
	root.Title = "Entigo Infralib Agent config"
	return root, nil
}

func objectSchema(fields []ConfigField) (*Schema, error) {
	s := &Schema{Type: "object", Properties: make(map[string]*Schema), AdditionalProperties: false}
	for _, f := range fields {
		fs, err := fieldSchema(f)
		if err != nil {
			return nil, err
		}
		s.Properties[f.Name] = fs
		if f.Doc.Required {
			s.Required = append(s.Required, f.Name)
		}
	}
	return s, nil
}

func fieldSchema(f ConfigField) (*Schema, error) {
	s, err := typeSchema(f)
	if err != nil {
		return nil, err
	}
	if len(f.Doc.Values) > 0 {
		s.Enum = f.Doc.Values
	}
	if f.List {
		s = &Schema{Type: "array", Items: s}
	}
	s.Description = f.Doc.Description
	s.Deprecated = f.Doc.Deprecated
	s.Default = f.Doc.Default
	return s, nil
}

func typeSchema(f ConfigField) (*Schema, error) {
	switch f.Type.Kind() {
	case reflect.Struct:
		return objectSchema(f.Children)
	case reflect.Map:
		values, err := valueSchema(f.Type.Elem())
		if err != nil {
			return nil, fmt.Errorf("config field %s: %w", f.Path, err)
		}
		return &Schema{Type: "object", AdditionalProperties: values}, nil
	default:
		s, err := valueSchema(f.Type)
		if err != nil {
			return nil, fmt.Errorf("config field %s: %w", f.Path, err)
		}
		return s, nil
	}
}

func valueSchema(t reflect.Type) (*Schema, error) {
	switch t.Kind() {
	case reflect.String:
		return &Schema{Type: "string"}, nil
	case reflect.Bool:
		return &Schema{Type: "boolean"}, nil
	case reflect.Int, reflect.Int32, reflect.Int64:
		return &Schema{Type: "integer"}, nil
	case reflect.Interface:
		return &Schema{}, nil
	default:
		return nil, fmt.Errorf("unsupported type %s", t)
	}
}

func configYAML(fields []ConfigField, depth int) string {
	var b strings.Builder
	for _, f := range fields {
		indent := strings.Repeat("  ", depth)
		if len(f.Children) == 0 {
			fmt.Fprintf(&b, "%s%s: %s\n", indent, f.Name, yamlType(f))
			continue
		}
		fmt.Fprintf(&b, "%s%s:\n", indent, f.Name)
		if !f.List {
			b.WriteString(configYAML(f.Children, depth+1))
			continue
		}
		children := configYAML(f.Children, depth+2)
		itemIndent := strings.Repeat("  ", depth+1)
		b.WriteString(itemIndent + "- " + strings.TrimPrefix(children, itemIndent+"  "))
	}
	return b.String()
}

func yamlType(f ConfigField) string {
	var name string
	switch {
	case f.Doc.Hint != "":
		name = f.Doc.Hint
	case len(f.Doc.Values) > 0 && !f.List:
		name = strings.Join(f.Doc.Values, " | ")
	case f.Type.Kind() == reflect.Map:
		name = "map[string]" + goTypeName(f.Type.Elem())
	default:
		name = goTypeName(f.Type)
	}
	if f.List {
		name = "[]" + name
	}
	if f.Doc.Deprecated {
		name = "deprecated - " + name
	}
	return name
}

func goTypeName(t reflect.Type) string {
	if t.Kind() == reflect.Interface {
		return "any"
	}
	return t.Kind().String()
}

func ConfigMarkdown() (string, error) {
	fields, err := ConfigFields()
	if err != nil {
		return "", err
	}
	return "# Config\n\n" + configExample(fields) + "\n\n" + configList(fields, 0, false) + "\n", nil
}

func configExample(fields []ConfigField) string {
	return "```yaml\n" + configYAML(fields, 0) + "```"
}

func configList(fields []ConfigField, depth int, readme bool) string {
	var lines []string
	for _, f := range fields {
		lines = append(lines, fmt.Sprintf("%s* %s - %s", strings.Repeat("  ", depth), f.Name, fieldText(f, readme)))
		if len(f.Children) > 0 {
			lines = append(lines, configList(f.Children, depth+1, readme))
		}
	}
	return strings.Join(lines, "\n")
}

func fieldText(f ConfigField, readme bool) string {
	var b strings.Builder
	if f.Doc.Required {
		b.WriteString("**required**, ")
	}
	if f.Doc.Deprecated {
		b.WriteString("**deprecated**, ")
	}
	b.WriteString(sentence(f.Doc.Description))
	if len(f.Doc.Values) > 0 {
		fmt.Fprintf(&b, " Possible values: `%s`.", strings.Join(f.Doc.Values, " | "))
	}
	if f.Doc.DefaultText != "" {
		fmt.Fprintf(&b, " Default: **%s**.", formatDefault(f))
	}
	if f.Doc.ReadmeLink != "" && readme {
		fmt.Fprintf(&b, " More info in %s.", f.Doc.ReadmeLink)
	}
	return b.String()
}

func sentence(text string) string {
	if text == "" || strings.HasSuffix(text, ".") {
		return text
	}
	return text + "."
}

func formatDefault(f ConfigField) string {
	if f.List {
		return "`" + f.Doc.DefaultText + "`"
	}
	return f.Doc.DefaultText
}

func joinPath(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "." + name
}

func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}
