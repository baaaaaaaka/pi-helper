package scenarios

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/fakemodel"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

const formulaCode = "<pre><code>\\frac{a}{b}</code></pre>"

// cxp turns/formula_test.go. The stand-in Node delegates all commands
// except rendering, so the Pi host and Pi itself still run normally.
func TestFormulaRenderedAsCodeAndImage(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "turns", "FORMULA", harness.Options{
		Guarantees: []string{"D13"}, Budget: 150 * time.Second, NoStart: true,
		Title: "formula delivery is code during renderer install, code plus image after install, and code if Graph rejects the image",
	})
	modelCount(s, 4)
	fifo, started := installFormulaStandIns(s)
	s.StartSUT()
	control := readyControlChat(s)
	work, _ := newWorkChat(s, control, "formula")
	cold := askFormula(s, control.ID, work.ID, s.Token("cold"))
	s.Check("cold Node acquisition leaves only TeX code", cold.Hosted == 0 && strings.Contains(cold.Content, formulaCode),
		"code block, no image", cold.Content)
	pollAfter(s, work.ID)
	during := askFormula(s, control.ID, work.ID, s.Token("during"))
	s.Require("renderer installation starts without holding the answer", commandLimit, func() (bool, string) {
		_, err := os.Stat(started)
		return err == nil, fmt.Sprint(err)
	})
	s.Check("installing renderer leaves only TeX code", during.Hosted == 0 && strings.Contains(during.Content, formulaCode),
		"code block, no image", during.Content)

	releaseFormulaInstall(s, fifo)
	published := filepath.Join(s.Env.CacheDir, "pih", "math", "mathjax-4.1.2_resvg-js-2.6.2_ch1", "renderer.mjs")
	s.Require("renderer staged install is published", commandLimit, func() (bool, string) {
		_, err := os.Stat(published)
		return err == nil, fmt.Sprint(err)
	})
	after := askFormula(s, control.ID, work.ID, s.Token("after"))
	s.Check("a ready renderer appends the image after the TeX block", after.Hosted == 1 &&
		inOrder(after.Content, formulaCode, "<img") && strings.Contains(after.Content, "alt=\"Rendered TeX formula\""),
		"code then one hosted formula image", after.Content)

	fault := s.Graph.AddFault(fakegraph.Fault{Name: "image-refused", Kind: fakegraph.FaultStatus, Status: http.StatusRequestEntityTooLarge,
		Method: http.MethodPost, ChatID: work.ID, Times: 1, Match: func(r fakegraph.Request) bool { return strings.Contains(r.Body, "hostedContents/") }})
	token := s.Token("refused")
	refused := askFormula(s, control.ID, work.ID, token)
	s.Check("Graph image rejection retains one code-only answer", fault.Fired() == 1 && refused.Hosted == 0 &&
		strings.Contains(refused.Content, formulaCode) && countIn(s, work.ID, "Result for "+token) == 1,
		"one 413 and one code-only final", refused.Content)
}

func releaseFormulaInstall(s *scenario, fifo string) {
	s.T.Helper()
	ctx, cancel := context.WithTimeout(s.Ctx(), commandLimit)
	defer cancel()
	testOK(s.T, exec.CommandContext(ctx, "/bin/sh", "-c", "printf 'release\\n' > \"$1\"", "sh", fifo).Run())
}

func installFormulaStandIns(s *scenario) (string, string) {
	t := s.T
	t.Helper()
	bin := t.TempDir()
	node, err := exec.LookPath("node")
	testOK(t, err)
	fifo, started := filepath.Join(bin, "release"), filepath.Join(bin, "npm-started")
	testOK(t, syscall.Mkfifo(fifo, 0o600))
	npm := fmt.Sprintf("#!/bin/sh\nset -eu\n: > %s\nread -r release < %s\n"+
		"mkdir -p node_modules/mathjax node_modules/@resvg/resvg-js\n"+
		"printf '{}' > node_modules/mathjax/package.json\nprintf '{}' > node_modules/@resvg/resvg-js/package.json\n",
		strconv.Quote(started), strconv.Quote(fifo))
	testOK(t, os.WriteFile(filepath.Join(bin, "npm"), []byte(npm), 0o700))
	var img bytes.Buffer
	testOK(t, png.Encode(&img, image.NewGray(image.Rect(0, 0, 40, 20))))
	result := fmt.Sprintf("{\"results\":[{\"index\":0,\"png\":%q,\"width\":40,\"height\":20}]}", base64.StdEncoding.EncodeToString(img.Bytes()))
	wrapper := fmt.Sprintf("#!/bin/sh\ncase \"$1\" in\n*/renderer.mjs) cat > /dev/null; printf '%%s' '%s';;\n*) exec %s \"$@\";;\nesac\n",
		result, strconv.Quote(node))
	testOK(t, os.WriteFile(filepath.Join(bin, "node"), []byte(wrapper), 0o700))
	s.Opts.UserEnv["PATH"] = bin + string(os.PathListSeparator) + os.Getenv("PATH")
	return fifo, started
}

func askFormula(s *scenario, control, chat, token string) fakegraph.Message {
	s.T.Helper()
	header := "Result for " + token
	enqueue(s, fakemodel.Text(header+":\n\n<m>\\frac{a}{b}</m>\n\nDone."))
	post(s, chat, "Show a fraction "+token)
	awaitMessage(s, chat, header)
	awaitMessage(s, control, token)
	return s.SUTMessagesContaining(chat, header)[0]
}
