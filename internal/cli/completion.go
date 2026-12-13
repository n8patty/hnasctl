package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"
)

// GenerateBashCompletion writes a Bash completion script for the command tree.
func GenerateBashCompletion(root *Command, w io.Writer) {
	topCmds := collectSubcommandNames(root)
	globalFlags := collectFlagSpecs(root.Flags)

	fmt.Fprintf(w, `# bash completion for %s
_%s_completions() {
    local cur prev words cword
    COMPREPLY=()
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"

    local top_commands="%s"
    local global_flags="%s"

    if [[ ${COMP_CWORD} -eq 1 ]]; then
        COMPREPLY=( $(compgen -W "${top_commands} ${global_flags}" -- "${cur}") )
        return 0
    fi

    case "${COMP_WORDS[1]}" in
`, root.Name, root.Name, strings.Join(topCmds, " "), strings.Join(globalFlags, " "))

	for _, sub := range root.Subcommands {
		if sub.Hidden {
			continue
		}
		names := append([]string{sub.Name}, sub.Aliases...)
		subNames := collectSubcommandNames(sub)
		subFlags := collectFlagSpecs(sub.Flags)
		all := strings.TrimSpace(strings.Join(append(subNames, subFlags...), " "))
		fmt.Fprintf(w, "        %s)\n            COMPREPLY=( $(compgen -W \"%s ${global_flags}\" -- \"${cur}\") )\n            return 0\n            ;;\n",
			strings.Join(names, "|"), all)
	}

	fmt.Fprintf(w, `    esac
    COMPREPLY=( $(compgen -W "${global_flags}" -- "${cur}") )
}

complete -F _%s_completions %s
`, root.Name, root.Name)
}

// GenerateZshCompletion writes a Zsh completion script for the command tree.
func GenerateZshCompletion(root *Command, w io.Writer) {
	fmt.Fprintf(w, `#compdef %s
_%s() {
    local -a commands
    commands=(
`, root.Name, root.Name)
	for _, sub := range root.Subcommands {
		if sub.Hidden {
			continue
		}
		desc := strings.ReplaceAll(sub.Short, "'", "")
		fmt.Fprintf(w, "        '%s:%s'\n", sub.Name, desc)
	}
	fmt.Fprintf(w, `    )
    _arguments -C \
        '1:command:->cmd' \
        '*::arg:->args'

    case "$state" in
        cmd)
            _describe -t commands '%s commands' commands
            ;;
        args)
            case "$line[1]" in
`, root.Name)

	for _, sub := range root.Subcommands {
		if sub.Hidden || len(sub.Subcommands) == 0 {
			continue
		}
		fmt.Fprintf(w, "                %s)\n                    local -a subcmds\n                    subcmds=(\n", sub.Name)
		for _, child := range sub.Subcommands {
			if child.Hidden {
				continue
			}
			desc := strings.ReplaceAll(child.Short, "'", "")
			fmt.Fprintf(w, "                        '%s:%s'\n", child.Name, desc)
		}
		fmt.Fprintln(w, "                    )")
		fmt.Fprintf(w, "                    _describe -t subcmds '%s subcommands' subcmds\n                    ;;\n", sub.Name)
	}

	fmt.Fprintf(w, `            esac
            ;;
    esac
}
compdef _%s %s
`, root.Name, root.Name)
}

// GenerateFishCompletion writes a Fish shell completion script for the command tree.
func GenerateFishCompletion(root *Command, w io.Writer) {
	fmt.Fprintf(w, "# fish completion for %s\n", root.Name)
	fmt.Fprintf(w, "complete -c %s -f\n", root.Name)
	for _, sub := range root.Subcommands {
		if sub.Hidden {
			continue
		}
		desc := strings.ReplaceAll(sub.Short, "'", "")
		fmt.Fprintf(w, "complete -c %s -n '__fish_use_subcommand' -a '%s' -d '%s'\n", root.Name, sub.Name, desc)
		for _, child := range sub.Subcommands {
			if child.Hidden {
				continue
			}
			cdesc := strings.ReplaceAll(child.Short, "'", "")
			fmt.Fprintf(w, "complete -c %s -n '__fish_seen_subcommand_from %s' -a '%s' -d '%s'\n", root.Name, sub.Name, child.Name, cdesc)
		}
	}
}

func collectSubcommandNames(c *Command) []string {
	var out []string
	for _, sub := range c.Subcommands {
		if sub.Hidden {
			continue
		}
		out = append(out, sub.Name)
	}
	return out
}

func collectFlagSpecs(fs *flag.FlagSet) []string {
	if fs == nil {
		return nil
	}
	var out []string
	fs.VisitAll(func(f *flag.Flag) {
		if len(f.Name) == 1 {
			out = append(out, "-"+f.Name)
		} else {
			out = append(out, "--"+f.Name)
		}
	})
	return out
}
