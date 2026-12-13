package cli

import (
	"bytes"
	"context"
	"flag"
	"strings"
	"testing"
)

func TestInterleavedFlagsAndAliases(t *testing.T) {
	var outFmt, evsID string
	var verbose bool
	var gotArgs []string

	rootFlags := flag.NewFlagSet("root", flag.ContinueOnError)
	rootFlags.StringVar(&outFmt, "output", "table", "output format")
	rootFlags.StringVar(&outFmt, "o", "table", "output format")
	rootFlags.BoolVar(&verbose, "v", false, "verbose")

	subFlags := flag.NewFlagSet("get", flag.ContinueOnError)
	subFlags.StringVar(&evsID, "evs", "", "evs filter")

	root := &Command{Name: "hnasctl", Flags: rootFlags}
	fsCmd := &Command{Name: "fs", Aliases: []string{"filesystems"}}
	getCmd := &Command{
		Name:  "get",
		Flags: subFlags,
		Run: func(ctx context.Context, args []string) error {
			gotArgs = args
			return nil
		},
	}
	fsCmd.AddCommand(getCmd)
	root.AddCommand(fsCmd)

	var outBuf, errBuf bytes.Buffer
	// Mix global flag before subcommand, alias, positional arg, local flag, and global flag after positional arg!
	err := root.Execute(context.Background(), []string{"-v", "filesystems", "get", "fs-42", "--evs", "2", "-o", "json"}, &outBuf, &errBuf)
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if !verbose || outFmt != "json" || evsID != "2" {
		t.Fatalf("flags parsed wrong: verbose=%v outFmt=%q evsID=%q", verbose, outFmt, evsID)
	}
	if len(gotArgs) != 1 || gotArgs[0] != "fs-42" {
		t.Fatalf("unexpected positional args: %v", gotArgs)
	}
}

func TestUnknownCommandSuggestion(t *testing.T) {
	root := &Command{Name: "hnasctl"}
	root.AddCommand(&Command{Name: "nodes", Short: "List nodes"})

	var outBuf, errBuf bytes.Buffer
	err := root.Execute(context.Background(), []string{"noded"}, &outBuf, &errBuf)
	if err == nil {
		t.Fatal("expected error for unknown command")
	}
	if !strings.Contains(errBuf.String(), "Did you mean this?") || !strings.Contains(errBuf.String(), "nodes") {
		t.Fatalf("expected suggestion for 'nodes', got: %s", errBuf.String())
	}
}

func TestCompletionGeneration(t *testing.T) {
	root := &Command{Name: "hnasctl"}
	root.AddCommand(&Command{Name: "nodes", Short: "Nodes"})

	var b bytes.Buffer
	GenerateBashCompletion(root, &b)
	if !strings.Contains(b.String(), "complete -F _hnasctl_completions hnasctl") {
		t.Fatalf("unexpected bash completion: %s", b.String())
	}
	b.Reset()
	GenerateZshCompletion(root, &b)
	if !strings.Contains(b.String(), "#compdef hnasctl") {
		t.Fatalf("unexpected zsh completion: %s", b.String())
	}
	b.Reset()
	GenerateFishCompletion(root, &b)
	if !strings.Contains(b.String(), "complete -c hnasctl") {
		t.Fatalf("unexpected fish completion: %s", b.String())
	}
}
