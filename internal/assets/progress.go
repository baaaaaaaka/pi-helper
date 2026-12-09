package assets

import (
	"fmt"
	"io"
)

const progressPercentStep = 25

// WithProgress returns a manager that reports new installations to out.
func (m *Manager) WithProgress(out io.Writer, name string) *Manager {
	if out == nil {
		return m
	}
	copy := *m
	copy.output, copy.name = out, name
	return &copy
}

func (m *Manager) report(format string, values ...any) *Error {
	if m.output == nil {
		return nil
	}
	_, err := fmt.Fprintf(m.output, format+"\n", append([]any{m.name}, values...)...)
	if err != nil {
		return &Error{Disk, "write installation progress", err}
	}
	return nil
}

func (m *Manager) progressReader(r io.Reader, offset, size int64) io.Reader {
	if m.output == nil {
		return r
	}
	return &downloadProgress{reader: r, manager: m, received: offset, size: size}
}

type downloadProgress struct {
	reader         io.Reader
	manager        *Manager
	received, size int64
}

func (p *downloadProgress) Read(buf []byte) (int, error) {
	prior := p.received * 100 / p.size
	n, err := p.reader.Read(buf)
	p.received += int64(n)
	current := min(100, p.received*100/p.size)
	if current/progressPercentStep > prior/progressPercentStep {
		if progressErr := p.manager.report("Downloading %s... %d%%", current); progressErr != nil {
			return n, progressErr
		}
	}
	return n, err
}
