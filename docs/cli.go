package docs

import (
	"fmt"
	"strconv"
	"strings"

	agentcli "github.com/entigolabs/entigo-infralib-agent/cli"
	"github.com/urfave/cli/v3"
)

type App struct {
	Name     string    `json:"name"`
	Usage    string    `json:"usage"`
	Commands []Command `json:"commands"`
}

type Command struct {
	Name        string   `json:"name"`
	Aliases     []string `json:"aliases,omitempty"`
	Usage       string   `json:"usage"`
	Description string   `json:"description,omitempty"`
	Flags       []Flag   `json:"flags"`
}

type Flag struct {
	Name     string   `json:"name"`
	Aliases  []string `json:"aliases,omitempty"`
	Type     string   `json:"type"`
	Usage    string   `json:"usage"`
	Default  string   `json:"default,omitempty"`
	EnvVars  []string `json:"env_vars,omitempty"`
	Required bool     `json:"required,omitempty"`
}

func CLI() App {
	app := agentcli.NewApp()
	return App{Name: app.Name, Usage: app.Usage, Commands: Commands()}
}

func (a App) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s\n", a.Name, a.Usage)
	for _, cmd := range a.Commands {
		fmt.Fprintf(&b, "\n## %s\n\n%s\n", cmd.Name, cmd.Markdown())
	}
	return b.String()
}

func Commands() []Command {
	var commands []Command
	for _, cmd := range agentcli.NewApp().Commands {
		if cmd.Hidden {
			continue
		}
		commands = append(commands, Command{
			Name:        cmd.Name,
			Aliases:     nonEmpty(cmd.Aliases),
			Usage:       cmd.Usage,
			Description: cmd.Description,
			Flags:       commandFlags(cmd),
		})
	}
	return commands
}

func commandFlags(cmd *cli.Command) []Flag {
	var flags []Flag
	for _, f := range cmd.Flags {
		if v, ok := f.(cli.VisibleFlag); ok && !v.IsVisible() {
			continue
		}
		names := f.Names()
		flag := Flag{Name: names[0], Aliases: nonEmpty(names[1:]), Type: flagType(f)}
		if d, ok := f.(cli.DocGenerationFlag); ok {
			flag.Usage = d.GetUsage()
			flag.Default = flagDefault(d)
			flag.EnvVars = d.GetEnvVars()
		}
		if r, ok := f.(cli.RequiredFlag); ok {
			flag.Required = r.IsRequired()
		}
		flags = append(flags, flag)
	}
	return flags
}

func flagType(f cli.Flag) string {
	if generic, ok := f.(*cli.GenericFlag); ok {
		if t, ok := generic.Value.(cli.SchemaTyper); ok {
			return t.SchemaType()
		}
	}
	if t, ok := f.(cli.SchemaTyper); ok && t.SchemaType() != "" {
		return t.SchemaType()
	}
	return "string"
}

func flagDefault(f cli.DocGenerationFlag) string {
	if text := f.GetDefaultText(); text != "" {
		return text
	}
	value := f.GetValue()
	if unquoted, err := strconv.Unquote(value); err == nil {
		return unquoted
	}
	return value
}

func (c Command) Markdown() string {
	var b strings.Builder
	if c.Description != "" {
		b.WriteString(c.Description)
		b.WriteString("\n\n")
	}
	b.WriteString("OPTIONS:")
	for _, f := range c.Flags {
		b.WriteString("\n* ")
		b.WriteString(f.Name)
		b.WriteString(" - ")
		if f.Required {
			b.WriteString("**required**, ")
		}
		b.WriteString(f.Usage)
		if f.Default != "" {
			fmt.Fprintf(&b, " (default: **%s**)", f.Default)
		}
		if len(f.EnvVars) > 0 {
			fmt.Fprintf(&b, " [$%s]", strings.Join(f.EnvVars, ", $"))
		}
	}
	return b.String()
}

func nonEmpty(values []string) []string {
	var result []string
	for _, v := range values {
		if v != "" {
			result = append(result, v)
		}
	}
	return result
}
