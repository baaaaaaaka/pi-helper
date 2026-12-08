// Command bench generates deterministic pih performance fixtures.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
)

const defaultSeed = 21

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(2)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: bench generate|append-big|init-line|append-line [flags]")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(out)
	dir := flags.String("out", "", "fixture directory")
	seed := flags.Uint64("seed", defaultSeed, "fixture seed")
	kind := flags.String("kind", "", "L-INDEX, L-BIG, L-LINE or L-GRAPH")
	round := flags.Int("round", 0, "L-BIG append round (starting at 1)")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if *dir == "" || flags.NArg() != 0 {
		return errors.New("specify -out DIR and no positional arguments")
	}
	switch args[0] {
	case "generate":
		return generate(*dir, *kind, *seed)
	case "append-big":
		return appendBig(*dir, bigGrowingFiles, bigFileBytes, *round)
	case "init-line":
		if err := newDirectory(*dir); err != nil {
			return err
		}
		return initLines(*dir, *seed)
	case "append-line":
		done, err := appendLines(*dir, *seed, lineBytes, lineChunkBytes)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "complete=%t\n", done)
		return err
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func generate(dir, kind string, seed uint64) error {
	switch kind {
	case "L-INDEX", "L-BIG", "L-LINE", "L-GRAPH":
	default:
		return fmt.Errorf("unknown fixture %q", kind)
	}
	if err := newDirectory(dir); err != nil {
		return err
	}
	rng := rngForSeed(seed)
	switch kind {
	case "L-INDEX":
		return generateIndex(dir, rng, indexSessions, indexWorkChats)
	case "L-BIG":
		return generateBig(dir, rng, bigFiles, bigFileBytes)
	case "L-LINE":
		if err := initLines(dir, seed); err != nil {
			return err
		}
		return fillLines(dir, seed, lineBytes, lineChunkBytes)
	default:
		return generateGraph(dir, rng, graphBacklog)
	}
}

func newDirectory(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0755); err != nil {
		return err
	}
	return os.Mkdir(dir, 0755)
}

func rngForSeed(seed uint64) *rand.Rand {
	return rand.New(rand.NewPCG(seed, defaultSeed))
}
