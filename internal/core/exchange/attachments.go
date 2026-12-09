package exchange

import (
	"path"
	"path/filepath"
	"strings"
)

const cliAttachments = "cli-requests"

// CLIAttachmentDir locates the shared staging directory for a CLI request.
func CLIAttachmentDir(anchor, id string) string {
	return filepath.Join(filepath.Dir(anchor), cliAttachments, id+".d")
}

func cliAttachmentAt(anchor, id, file string) string {
	slashed := file
	// The mailbox may be read by an owner on a different operating system.
	if strings.HasPrefix(file, `\\`) || (len(file) > 2 && file[1] == ':' && file[2] == '\\') {
		slashed = strings.ReplaceAll(file, `\`, "/")
	}
	if !filepath.IsAbs(file) && !strings.HasPrefix(slashed, "/") && slashed == file {
		return file
	}
	dir, name := path.Split(slashed)
	dir = strings.TrimSuffix(dir, "/")
	if path.Base(dir) == id+".d" && path.Base(path.Dir(dir)) == cliAttachments &&
		filepath.IsLocal(id+".d") && filepath.Base(id+".d") == id+".d" && filepath.IsLocal(name) && filepath.Base(name) == name && name != "." {
		return filepath.Join(CLIAttachmentDir(anchor, id), name)
	}
	return file
}
