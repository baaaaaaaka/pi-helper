package provider

import (
	"encoding/json"
	"testing"
)

func TestPiJSONCommentsAndCommas(t *testing.T) {
	input := []byte("\xef\xbb\xbf" + `{"providers":{"x":{"baseUrl":"http://test", // keep the string intact
 "models":[{"id":"a",},],},},}`)
	var doc struct {
		Providers map[string]struct {
			BaseURL string
			Models  []struct{ ID string }
		}
	}
	if err := json.Unmarshal(localJSON(input), &doc); err != nil {
		t.Fatal(err)
	}
	model := doc.Providers["x"]
	if model.BaseURL != "http://test" || len(model.Models) != 1 || model.Models[0].ID != "a" {
		t.Fatal(model)
	}
	if json.Valid(localJSON([]byte("1// comment\n2"))) {
		t.Fatal("comment merged distinct tokens")
	}
}
