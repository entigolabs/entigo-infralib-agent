package docs

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

const readmePath = "../README.md"

func TestReadmeUpToDate(t *testing.T) {
	content, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := UpdateReadme(content)
	if err != nil {
		t.Fatal(err)
	}
	if string(updated) != string(content) {
		t.Fatal("README.md generated sections are out of date, run: go generate ./docs")
	}
}

func TestReadmeHasAllBlocks(t *testing.T) {
	content, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := Blocks()
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, match := range beginMarker.FindAllSubmatch(content, -1) {
		found = append(found, string(match[1]))
	}
	for id := range blocks {
		if !slices.Contains(found, id) {
			t.Errorf("README.md has no generated block %q", id)
		}
	}
}

func TestConfigSchema(t *testing.T) {
	if _, err := ConfigSchema(); err != nil {
		t.Fatal(err)
	}
}

func TestCommandsDocumented(t *testing.T) {
	for _, cmd := range Commands() {
		if cmd.Description == "" {
			t.Errorf("command %s has no description", cmd.Name)
		}
		for _, flag := range cmd.Flags {
			if flag.Usage == "" {
				t.Errorf("command %s flag %s has no usage", cmd.Name, flag.Name)
			}
			if strings.Contains(flag.Usage, "`") {
				t.Errorf("command %s flag %s usage has a backtick, urfave/cli shows the quoted text as the value placeholder", cmd.Name, flag.Name)
			}
		}
	}
}

func TestReadmeLinksResolve(t *testing.T) {
	content, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatal(err)
	}
	anchors := headingAnchors(string(content))
	fields, err := ConfigFields()
	if err != nil {
		t.Fatal(err)
	}
	var check func([]ConfigField)
	check = func(fields []ConfigField) {
		for _, f := range fields {
			if match := readmeAnchor.FindStringSubmatch(f.Doc.ReadmeLink); f.Doc.ReadmeLink != "" &&
				(match == nil || !anchors[match[1]]) {
				t.Errorf("config field %s readme link %q has no matching README heading", f.Path, f.Doc.ReadmeLink)
			}
			check(f.Children)
		}
	}
	check(fields)
}

var readmeAnchor = regexp.MustCompile(`^\[[^]]+]\(#([^)]+)\)$`)

// headingAnchors returns the anchors GitHub generates for markdown headings, numbering duplicates.
func headingAnchors(content string) map[string]bool {
	anchors := make(map[string]bool)
	counts := make(map[string]int)
	inCode := false
	for line := range strings.Lines(content) {
		if strings.HasPrefix(line, "```") && strings.Count(line, "```")%2 == 1 {
			inCode = !inCode
		}
		heading, ok := strings.CutPrefix(strings.TrimLeft(line, "#"), " ")
		if inCode || !ok || !strings.HasPrefix(line, "#") {
			continue
		}
		var slug strings.Builder
		for _, r := range strings.ToLower(strings.TrimSpace(heading)) {
			switch {
			case r == ' ':
				slug.WriteRune('-')
			case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
				slug.WriteRune(r)
			}
		}
		anchor := slug.String()
		if n := counts[anchor]; n > 0 {
			anchors[fmt.Sprintf("%s-%d", anchor, n)] = true
		} else {
			anchors[anchor] = true
		}
		counts[anchor]++
	}
	return anchors
}
