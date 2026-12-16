package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

// ErrHelpRequested is returned internally when -h/--help is passed.
var ErrHelpRequested = errors.New("help requested")

// ExitError wraps an error with a specific process exit code.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *ExitError) Unwrap() error {
	return e.Err
}

// Command represents a CLI command or subcommand with Cobra-like ergonomics and zero external dependencies.
type Command struct {
	Name        string
	Aliases     []string
	Use         string
	Short       string
	Long        string
	Example     string
	Flags       *flag.FlagSet
	Subcommands []*Command
	Run         func(ctx context.Context, args []string) error
	Hidden      bool

	parent *Command
}

// AddCommand registers one or more child subcommands.
func (c *Command) AddCommand(cmds ...*Command) {
	for _, sub := range cmds {
		sub.parent = c
		c.Subcommands = append(c.Subcommands, sub)
	}
}

// CommandPath returns the full space-separated command invocation path (e.g. "hnasctl fs list").
func (c *Command) CommandPath() string {
	if c.parent == nil {
		return c.Name
	}
	return c.parent.CommandPath() + " " + c.Name
}

// Execute routes args through the command tree, parsing persistent and local flags in any position.
func (c *Command) Execute(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}

	target, remaining := c.resolveSubcommand(args)

	// Collect all flag sets along the ancestor chain (root -> ... -> target).
	chain := target.ancestorChain()
	flagSets := make([]*flag.FlagSet, 0, len(chain))
	for _, cmd := range chain {
		if cmd.Flags != nil {
			flagSets = append(flagSets, cmd.Flags)
		}
	}

	posArgs, helpWanted, err := parseInterleavedFlags(flagSets, remaining)
	if helpWanted {
		target.PrintHelp(stdout)
		return nil
	}
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n\nRun '%s --help' for usage.\n", err, target.CommandPath())
		return &ExitError{Code: 2, Err: err}
	}

	// If the user passed a positional argument that looks like an unknown subcommand
	// on a group command (no Run handler), give a helpful suggestion.
	if target.Run == nil {
		if len(posArgs) > 0 {
			if posArgs[0] == "help" {
				if len(posArgs) > 1 {
					sub, _ := target.resolveSubcommand(posArgs[1:])
					sub.PrintHelp(stdout)
					return nil
				}
				target.PrintHelp(stdout)
				return nil
			}
			msg := fmt.Sprintf("unknown command %q for %q", posArgs[0], target.CommandPath())
			if suggestion := target.suggestSubcommand(posArgs[0]); suggestion != "" {
				msg += fmt.Sprintf("\n\nDid you mean this?\n\t%s", suggestion)
			}
			fmt.Fprintf(stderr, "Error: %s\n\nRun '%s --help' for usage.\n", msg, target.CommandPath())
			return &ExitError{Code: 2, Err: errors.New(msg)}
		}
		target.PrintHelp(stdout)
		return nil
	}

	return target.Run(ctx, posArgs)
}

func (c *Command) ancestorChain() []*Command {
	var chain []*Command
	for cur := c; cur != nil; cur = cur.parent {
		chain = append(chain, cur)
	}
	// Reverse to root-first order.
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}

// resolveSubcommand walks down subcommands while preserving flags that appear before subcommand names.
func (c *Command) resolveSubcommand(args []string) (*Command, []string) {
	cur := c
	var preserved []string

	i := 0
	for i < len(args) {
		tok := args[i]
		if tok == "--" {
			preserved = append(preserved, args[i:]...)
			break
		}
		if strings.HasPrefix(tok, "-") && tok != "-" {
			preserved = append(preserved, tok)
			// Check if this flag takes a separate value argument so we don't mistake its value for a subcommand.
			if !strings.Contains(tok, "=") {
				flagName := strings.TrimLeft(tok, "-")
				if flagName != "h" && flagName != "help" && cur.flagTakesValue(flagName) && i+1 < len(args) {
					i++
					preserved = append(preserved, args[i])
				}
			}
			i++
			continue
		}

		if sub := cur.findSubcommand(tok); sub != nil {
			cur = sub
			i++
			continue
		}

		// Remaining tokens belong to cur.
		preserved = append(preserved, args[i:]...)
		break
	}

	return cur, preserved
}

func (c *Command) findSubcommand(name string) *Command {
	for _, sub := range c.Subcommands {
		if sub.Name == name {
			return sub
		}
		for _, alias := range sub.Aliases {
			if alias == name {
				return sub
			}
		}
	}
	return nil
}

func (c *Command) flagTakesValue(name string) bool {
	for cur := c; cur != nil; cur = cur.parent {
		if cur.Flags == nil {
			continue
		}
		if f := cur.Flags.Lookup(name); f != nil {
			return !isBoolFlag(f)
		}
	}
	return false
}

type boolFlagger interface {
	IsBoolFlag() bool
}

func isBoolFlag(f *flag.Flag) bool {
	if bf, ok := f.Value.(boolFlagger); ok {
		return bf.IsBoolFlag()
	}
	return false
}

// parseInterleavedFlags supports flags before, between, and after positional arguments,
// across both persistent ancestor FlagSets and the leaf command's FlagSet.
func parseInterleavedFlags(flagSets []*flag.FlagSet, args []string) ([]string, bool, error) {
	lookup := func(name string) *flag.Flag {
		// Search leaf-first so local flags can override global ones if needed.
		for i := len(flagSets) - 1; i >= 0; i-- {
			if f := flagSets[i].Lookup(name); f != nil {
				return f
			}
		}
		return nil
	}

	var posArgs []string
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(tok, "-") || tok == "-" {
			posArgs = append(posArgs, tok)
			continue
		}

		if strings.HasPrefix(tok, "---") {
			return nil, false, fmt.Errorf("unknown flag: %s", tok)
		}
		raw := strings.TrimPrefix(strings.TrimPrefix(tok, "--"), "-")
		if raw == "h" || raw == "help" {
			return nil, true, nil
		}

		name := raw
		hasVal := false
		val := ""
		if eqIdx := strings.IndexByte(raw, '='); eqIdx >= 0 {
			name = raw[:eqIdx]
			val = raw[eqIdx+1:]
			hasVal = true
		}

		f := lookup(name)
		if f == nil {
			return nil, false, fmt.Errorf("unknown flag: %s", tok)
		}

		if isBoolFlag(f) {
			if !hasVal {
				val = "true"
			}
			if err := f.Value.Set(val); err != nil {
				return nil, false, fmt.Errorf("invalid value %q for flag --%s: %w", val, name, err)
			}
			continue
		}

		if !hasVal {
			if i+1 >= len(args) {
				return nil, false, fmt.Errorf("flag --%s requires an argument", name)
			}
			i++
			val = args[i]
		}
		if err := f.Value.Set(val); err != nil {
			return nil, false, fmt.Errorf("invalid value %q for flag --%s: %w", val, name, err)
		}
	}

	return posArgs, false, nil
}

// PrintHelp renders formatted help output for this command.
func (c *Command) PrintHelp(w io.Writer) {
	if c.Long != "" {
		fmt.Fprintln(w, c.Long)
		fmt.Fprintln(w)
	} else if c.Short != "" {
		fmt.Fprintln(w, c.Short)
		fmt.Fprintln(w)
	}

	usage := c.CommandPath()
	if c.Use != "" {
		if strings.HasPrefix(c.Use, c.Name) {
			suffix := strings.TrimSpace(strings.TrimPrefix(c.Use, c.Name))
			if suffix != "" {
				usage += " " + suffix
			}
		} else {
			usage += " " + c.Use
		}
	} else if len(c.Subcommands) > 0 {
		usage += " <command> [flags]"
	} else {
		usage += " [flags]"
	}
	fmt.Fprintf(w, "Usage:\n  %s\n", usage)

	if len(c.Aliases) > 0 {
		fmt.Fprintf(w, "\nAliases:\n  %s, %s\n", c.Name, strings.Join(c.Aliases, ", "))
	}

	if len(c.Subcommands) > 0 {
		visible := make([]*Command, 0, len(c.Subcommands))
		maxWidth := 0
		for _, sub := range c.Subcommands {
			if sub.Hidden {
				continue
			}
			visible = append(visible, sub)
			label := sub.Name
			if len(sub.Aliases) > 0 {
				label += " (" + strings.Join(sub.Aliases, ",") + ")"
			}
			if len(label) > maxWidth {
				maxWidth = len(label)
			}
		}
		if len(visible) > 0 {
			fmt.Fprintln(w, "\nAvailable Commands:")
			for _, sub := range visible {
				label := sub.Name
				if len(sub.Aliases) > 0 {
					label += " (" + strings.Join(sub.Aliases, ",") + ")"
				}
				fmt.Fprintf(w, "  %-*s  %s\n", maxWidth, label, sub.Short)
			}
		}
	}

	if c.Flags != nil && hasFlags(c.Flags) {
		fmt.Fprintln(w, "\nFlags:")
		printFlagSet(w, c.Flags)
	}

	// Print global (ancestor) flags if we're in a subcommand.
	if c.parent != nil {
		chain := c.ancestorChain()
		printedHeader := false
		for _, anc := range chain[:len(chain)-1] {
			if anc.Flags != nil && hasFlags(anc.Flags) {
				if !printedHeader {
					fmt.Fprintln(w, "\nGlobal Flags:")
					printedHeader = true
				}
				printFlagSet(w, anc.Flags)
			}
		}
	}

	if c.Example != "" {
		fmt.Fprintln(w, "\nExamples:")
		for _, line := range strings.Split(strings.TrimSpace(c.Example), "\n") {
			fmt.Fprintf(w, "  %s\n", line)
		}
	}

	if len(c.Subcommands) > 0 {
		fmt.Fprintf(w, "\nUse \"%s <command> --help\" for more information about a command.\n", c.CommandPath())
	}
}

func hasFlags(fs *flag.FlagSet) bool {
	found := false
	fs.VisitAll(func(*flag.Flag) { found = true })
	return found
}

func printFlagSet(w io.Writer, fs *flag.FlagSet) {
	// Group short/long aliases that share the same flag.Value pointer.
	type flagEntry struct {
		names    []string
		usage    string
		defValue string
		isBool   bool
	}
	byVal := make(map[flag.Value]*flagEntry)
	var entries []*flagEntry

	fs.VisitAll(func(f *flag.Flag) {
		if existing, ok := byVal[f.Value]; ok {
			existing.names = append(existing.names, f.Name)
			if len(f.Usage) > len(existing.usage) {
				existing.usage = f.Usage
			}
			return
		}
		e := &flagEntry{
			names:    []string{f.Name},
			usage:    f.Usage,
			defValue: f.DefValue,
			isBool:   isBoolFlag(f),
		}
		byVal[f.Value] = e
		entries = append(entries, e)
	})

	// Sort names within each entry (short first, then long) and sort entries alphabetically by longest name.
	type rendered struct {
		spec  string
		usage string
	}
	rows := make([]rendered, 0, len(entries))
	maxSpec := 0
	for _, e := range entries {
		sort.Slice(e.names, func(i, j int) bool {
			if len(e.names[i]) != len(e.names[j]) {
				return len(e.names[i]) < len(e.names[j])
			}
			return e.names[i] < e.names[j]
		})
		parts := make([]string, 0, len(e.names))
		for _, n := range e.names {
			if len(n) == 1 {
				parts = append(parts, "-"+n)
			} else {
				parts = append(parts, "--"+n)
			}
		}
		spec := strings.Join(parts, ", ")
		if !e.isBool {
			spec += " <value>"
		}
		usage := e.usage
		if e.defValue != "" && e.defValue != "false" && e.defValue != "0" && e.defValue != "0s" {
			usage += fmt.Sprintf(" (default %q)", e.defValue)
		}
		if len(spec) > maxSpec {
			maxSpec = len(spec)
		}
		rows = append(rows, rendered{spec: spec, usage: usage})
	}

	sort.Slice(rows, func(i, j int) bool {
		return strings.TrimLeft(rows[i].spec, "-") < strings.TrimLeft(rows[j].spec, "-")
	})

	for _, r := range rows {
		fmt.Fprintf(w, "  %-*s  %s\n", maxSpec, r.spec, r.usage)
	}
}

func (c *Command) suggestSubcommand(typed string) string {
	best := ""
	bestDist := 3
	for _, sub := range c.Subcommands {
		if sub.Hidden {
			continue
		}
		candidates := append([]string{sub.Name}, sub.Aliases...)
		for _, cand := range candidates {
			d := levenshtein(typed, cand)
			if d < bestDist {
				bestDist = d
				best = sub.Name
			}
		}
	}
	return best
}

func levenshtein(a, b string) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			m := del
			if ins < m {
				m = ins
			}
			if sub < m {
				m = sub
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[lb]
}
