package docs

//go:generate go run ./docgen -readme ../README.md

import (
	"bytes"
	"fmt"
	"regexp"
)

var beginMarker = regexp.MustCompile(`<!-- BEGIN GENERATED: ([a-z0-9 -]+) -->\n`)

// ReplaceBlocks replaces the content between each pair of
// <!-- BEGIN GENERATED: id --> and <!-- END GENERATED: id --> markers with blocks[id].
func ReplaceBlocks(doc []byte, blocks map[string]string) ([]byte, error) {
	var out bytes.Buffer
	rest := doc
	for {
		loc := beginMarker.FindSubmatchIndex(rest)
		if loc == nil {
			out.Write(rest)
			return out.Bytes(), nil
		}
		id := string(rest[loc[2]:loc[3]])
		content, ok := blocks[id]
		if !ok {
			return nil, fmt.Errorf("unknown generated block %q", id)
		}
		end := []byte(fmt.Sprintf("<!-- END GENERATED: %s -->", id))
		endIdx := bytes.Index(rest[loc[1]:], end)
		if endIdx < 0 {
			return nil, fmt.Errorf("generated block %q has no end marker", id)
		}
		out.Write(rest[:loc[1]])
		out.WriteString(content)
		out.WriteString("\n")
		out.Write(end)
		rest = rest[loc[1]+endIdx+len(end):]
	}
}

func Blocks() (map[string]string, error) {
	blocks := make(map[string]string)
	for _, cmd := range Commands() {
		blocks["cli "+cmd.Name] = cmd.Markdown()
	}
	fields, err := ConfigFields()
	if err != nil {
		return nil, err
	}
	blocks["config yaml"] = configExample(fields)
	blocks["config fields"] = configList(fields, 0, true)
	return blocks, nil
}

func UpdateReadme(doc []byte) ([]byte, error) {
	blocks, err := Blocks()
	if err != nil {
		return nil, err
	}
	return ReplaceBlocks(doc, blocks)
}
