package mangatranslate

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProcessAndRender(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/process":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body["source_lang"] == "" || body["ocr_lang"] == "" {
				t.Fatalf("missing langs: %v", body)
			}
			if r.Header.Get("Authorization") != "Bearer tok" {
				t.Fatalf("missing token: %q", r.Header.Get("Authorization"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"blocks":        []Block{{ID: 0, Xyxy: [4]int{1, 2, 3, 4}, Text: "hola"}},
				"cleaned_image": "YQ==",
				"img_fmt":       "webp",
			})
		case "/render":
			_ = json.NewEncoder(w).Encode(map[string]any{"final_image": "Qg==", "img_fmt": "webp"})
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok")
	blocks, cleaned, err := c.Process(context.Background(), "aGk=", "Spanish", "latin", 1024, "webp")
	if err != nil {
		t.Fatal(err)
	}
	if len(blocks) != 1 || cleaned == "" {
		t.Fatalf("bad process result: %+v %q", blocks, cleaned)
	}
	blocks[0].Translation = "hello"
	final, err := c.Render(context.Background(), cleaned, blocks, RenderOpts{})
	if err != nil || final == "" {
		t.Fatalf("bad render: %v %q", err, final)
	}
}

func TestProcessErrorDetail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{"detail":"boom"}`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "")
	if _, _, err := c.Process(context.Background(), "aGk=", "Spanish", "latin", 1024, "webp"); err == nil {
		t.Fatal("expected error")
	}
}

func TestMissingServerURL(t *testing.T) {
	c := NewClient("", "")
	if _, _, err := c.Process(context.Background(), "aGk=", "Spanish", "latin", 1024, "webp"); err == nil {
		t.Fatal("expected error")
	}
}
