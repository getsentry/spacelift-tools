// Command stack-generator writes Spacelift stack resources for a repository's
// Terraform and Terragrunt folders.
//
//	stack-generator --config stack-generator.yaml --root ../.. \
//	  --walker terraform --out terraform_generated.tf
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/getsentry/spacelift-tools/stack-generator/stackgen"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "stack-generator:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("stack-generator", flag.ContinueOnError)
	configPath := fs.String("config", "stack-generator.yaml", "config file")
	root := fs.String("root", ".", "repository root; stack paths are relative to it")
	target := fs.String("walker", "", "walker to run, or \""+stackgen.TeamViewsTarget+"\"")
	out := fs.String("out", "", "file to write (default: stdout); written in full or not at all")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}

	cfg, err := stackgen.LoadConfig(*configPath)
	if err != nil {
		return err
	}
	gen, err := stackgen.New(cfg, *root)
	if err != nil {
		return err
	}
	if *target == "" {
		return fmt.Errorf("--walker is required (one of %s)", strings.Join(gen.Targets(), ", "))
	}

	if *out == "" {
		w := bufio.NewWriter(os.Stdout)
		if err := gen.Generate(w, *target); err != nil {
			return err
		}
		return w.Flush()
	}
	return writeFile(*out, func(w io.Writer) error { return gen.Generate(w, *target) })
}

// writeFile writes to a temp file next to path and renames it over path, so
// a failed run leaves the old file in place.
func writeFile(path string, write func(io.Writer) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	w := bufio.NewWriter(tmp)
	if err := write(w); err != nil {
		tmp.Close()
		return err
	}
	if err := w.Flush(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
