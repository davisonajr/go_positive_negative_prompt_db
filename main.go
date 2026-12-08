package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(1)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch cmd {
	case "init":
		err = cmdInit(args)
	case "create":
		err = cmdCreate(args)
	case "list":
		err = cmdList(args)
	case "tui", "browse":
		err = cmdTUI(args)
	case "get":
		err = cmdGet(args)
	case "update":
		err = cmdUpdate(args)
	case "delete":
		err = cmdDelete(args)
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		usage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// splitDB pulls out --db/-d PATH from args, returning the path and the rest.
func splitDB(args []string) (string, []string) {
	path := ""
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--db", "-d":
			if i+1 < len(args) {
				path = args[i+1]
				i++
			}
		default:
			rest = append(rest, args[i])
		}
	}
	return path, rest
}

func cmdInit(args []string) error {
	path, _ := splitDB(args)
	if path == "" {
		p, err := DBPath()
		if err != nil {
			return err
		}
		path = p
	}
	if err := Init(path); err != nil {
		return err
	}
	fmt.Printf("initialized database at %s\n", path)
	return nil
}

func cmdCreate(args []string) error {
	fs := flag.NewFlagSet("create", flag.ExitOnError)
	positive := fs.String("positive", "", "positive prompt (required)")
	negative := fs.String("negative", "", "negative prompt (required)")
	path := fs.String("db", "", "database path (default ~/.superdoutor/superdoutor.db)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *positive == "" || *negative == "" {
		return fmt.Errorf("--positive and --negative are required")
	}
	db, err := Open(*path)
	if err != nil {
		return err
	}
	defer db.Close()

	p, err := Create(db, *positive, *negative)
	if err != nil {
		return err
	}
	fmt.Printf("created prompt #%d\n", p.ID)
	return nil
}

func cmdList(args []string) error {
	path, _ := splitDB(args)
	db, err := Open(path)
	if err != nil {
		return err
	}
	defer db.Close()

	list, err := List(db)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("no prompts found")
		return nil
	}
	fmt.Printf("%-5s  %-30s  %-30s  %s\n", "ID", "POSITIVE", "NEGATIVE", "CREATED")
	fmt.Println("-----------------------------------------------------------------------------")
	for _, p := range list {
		fmt.Printf("%-5d  %-30s  %-30s  %s\n", p.ID, truncate(p.Positive, 30), truncate(p.Negative, 30), p.CreatedAt)
	}
	return nil
}

func cmdGet(args []string) error {
	path, rest := splitDB(args)
	fs := flag.NewFlagSet("get", flag.ExitOnError)
	id := fs.Int64("id", 0, "prompt id (required)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if *id <= 0 {
		return fmt.Errorf("--id is required")
	}
	db, err := Open(path)
	if err != nil {
		return err
	}
	defer db.Close()

	p, err := Get(db, *id)
	if err != nil {
		return err
	}
	fmt.Printf("#%d\n  positive:   %s\n  negative:   %s\n  created_at: %s\n", p.ID, p.Positive, p.Negative, p.CreatedAt)
	return nil
}

func cmdUpdate(args []string) error {
	path, rest := splitDB(args)
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	id := fs.Int64("id", 0, "prompt id (required)")
	positive := fs.String("positive", "", "new positive prompt")
	negative := fs.String("negative", "", "new negative prompt")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if *id <= 0 {
		return fmt.Errorf("--id is required")
	}
	if *positive == "" && *negative == "" {
		return fmt.Errorf("provide at least one of --positive/--negative")
	}
	db, err := Open(path)
	if err != nil {
		return err
	}
	defer db.Close()

	p, err := Update(db, *id, *positive, *negative)
	if err != nil {
		return err
	}
	fmt.Printf("updated prompt #%d\n", p.ID)
	return nil
}

func cmdDelete(args []string) error {
	path, rest := splitDB(args)
	fs := flag.NewFlagSet("delete", flag.ExitOnError)
	id := fs.Int64("id", 0, "prompt id (required)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if *id <= 0 {
		return fmt.Errorf("--id is required")
	}
	db, err := Open(path)
	if err != nil {
		return err
	}
	defer db.Close()

	if err := Delete(db, *id); err != nil {
		return err
	}
	fmt.Printf("deleted prompt #%d\n", id)
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func usage() {
	fmt.Fprint(os.Stderr, `superdoutor - manage positive/negative prompt duplets in sqlite

Usage:
  superdoutor init [flags]           Create ~/.superdoutor/ folder and database
  superdoutor create --positive P --negative N [flags]
  superdoutor list [flags]
  superdoutor tui [flags]            Interactive TUI browser (alias: browse)
  superdoutor get --id ID [flags]
  superdoutor update --id ID [--positive P] [--negative N] [flags]
  superdoutor delete --id ID [flags]

Flags:
  -d, --db PATH   Database path (default ~/.superdoutor/superdoutor.db)
`)
}
