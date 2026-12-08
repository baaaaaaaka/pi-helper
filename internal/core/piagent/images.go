package piagent

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/hostframe"
)

const (
	maxImages    = 32
	maxImageData = 11 << 20
)

type image struct {
	Type     string `json:"type"`
	MIMEType string `json:"mimeType"`
	Data     string `json:"data"`
}

func delivery(req engine.TurnRequest) (request, error) {
	q := request{Type: "deliver", InputID: req.TurnKey, Text: &req.Text}
	if req.TurnKey == "" || len(req.Images) > maxImages {
		return q, errors.New("invalid Pi input ID or image count")
	}
	if req.Queue {
		q.Mode = "follow_up"
	}
	remaining := maxImageData
	for _, path := range req.Images {
		data, err := readImage(path, remaining)
		if err != nil {
			return q, err
		}
		mime := http.DetectContentType(data)
		if !strings.HasPrefix(mime, "image/") {
			return q, errors.New("Pi attachment is not a supported image")
		}
		q.Images = append(q.Images, image{"image", mime, base64.StdEncoding.EncodeToString(data)})
		remaining -= len(data)
	}
	_, err := hostframe.Encode(q)
	return q, err
}

func readImage(path string, remaining int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > int64(remaining) {
		return nil, errors.Join(err, f.Close(), errors.New("Pi image exceeds input limit or is not a regular file"))
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(remaining)+1))
	if len(data) > remaining {
		err = errors.Join(err, errors.New("Pi image exceeds input limit"))
	}
	return data, errors.Join(err, f.Close())
}
