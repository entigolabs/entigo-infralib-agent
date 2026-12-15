package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"
	"path/filepath"

	"github.com/entigolabs/entigo-infralib-agent/docs"
)

func main() {
	readme := flag.String("readme", "", "README file to update in place")
	out := flag.String("out", "", "directory for config.schema.json, config.md, cli.json and cli.md")
	flag.Parse()
	if *readme == "" && *out == "" {
		log.Fatal("Nothing to generate, set -readme and/or -out")
	}
	if *readme != "" {
		if err := updateReadme(*readme); err != nil {
			log.Fatal(err)
		}
	}
	if *out != "" {
		if err := writeFiles(*out); err != nil {
			log.Fatal(err)
		}
	}
}

func updateReadme(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	updated, err := docs.UpdateReadme(content)
	if err != nil {
		return err
	}
	return os.WriteFile(path, updated, 0644)
}

func writeFiles(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	schema, err := docs.ConfigSchema()
	if err != nil {
		return err
	}
	if err = writeJSON(filepath.Join(dir, "config.schema.json"), schema); err != nil {
		return err
	}
	configMarkdown, err := docs.ConfigMarkdown()
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "config.md"), []byte(configMarkdown), 0644); err != nil {
		return err
	}
	app := docs.CLI()
	if err = writeJSON(filepath.Join(dir, "cli.json"), app); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "cli.md"), []byte(app.Markdown()), 0644)
}

func writeJSON(path string, value any) error {
	content, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(content, '\n'), 0644)
}
