package setup

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxAnswerBytes = 4096
	maxAnswers     = 16
)

type Terminal struct {
	In  io.Reader
	Out io.Writer
}

type terminalReadError struct {
	label string
	err   error
}

func (e terminalReadError) Error() string { return fmt.Sprintf("read %s: %v", e.label, e.err) }
func (e terminalReadError) Unwrap() error { return e.err }

func (t Terminal) Print(format string, args ...any) error {
	_, err := fmt.Fprintf(t.Out, format, args...)
	return err
}

// Ask follows the cxp init prompt. Read only this line so a foreground
// Pi login can read any subsequent input from the same terminal.
func (t Terminal) Ask(label, def string) (string, error) {
	if def != "" {
		label += " [" + def + "]"
	}
	if err := t.Print("%s: ", label); err != nil {
		return "", err
	}
	answer, err := readAnswer(t.In)
	if answer == "" {
		answer = def
	}
	if err != nil {
		return "", terminalReadError{label, err}
	}
	return answer, nil
}

func readAnswer(r io.Reader) (string, error) {
	var b strings.Builder
	var p [1]byte
	for range maxAnswerBytes {
		_, err := io.ReadFull(r, p[:])
		if errors.Is(err, io.EOF) && b.Len() > 0 {
			break
		}
		if err != nil {
			return "", err
		}
		if p[0] == '\n' {
			return cleanAnswer(b.String())
		}
		b.WriteByte(p[0])
	}
	if b.Len() < maxAnswerBytes {
		return cleanAnswer(b.String())
	}
	return "", errors.New("terminal answer is too long")
}

func cleanAnswer(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if strings.ContainsFunc(s, unicode.IsControl) {
		return "", errors.New("terminal answer contains a control character")
	}
	return s, nil
}

func (t Terminal) Required(label string) (string, error) {
	for range maxAnswers {
		s, err := t.Ask(label, "")
		if err != nil || s != "" {
			return s, err
		}
	}
	return "", fmt.Errorf("too many empty answers for %s", label)
}

func (t Terminal) YesNo(label, def string) (bool, error) {
	for range maxAnswers {
		s, err := t.Ask(label+" (y/n)", def)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(s) {
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		if err := t.Print("Enter y or n.\n"); err != nil {
			return false, err
		}
	}
	return false, fmt.Errorf("too many invalid answers for %s", label)
}

func (t Terminal) Number(label string, def, low, high int) (int, error) {
	for range maxAnswers {
		s, err := t.Ask(label, strconv.Itoa(def))
		if err != nil {
			return 0, err
		}
		n, err := strconv.Atoi(s)
		if err == nil && n >= low && n <= high {
			return n, nil
		}
		if err := t.Print("Enter a number from %d to %d.\n", low, high); err != nil {
			return 0, err
		}
	}
	return 0, fmt.Errorf("too many invalid answers for %s", label)
}
