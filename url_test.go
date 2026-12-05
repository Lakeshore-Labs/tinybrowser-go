package tinyshot

import (
	"bytes"
	"context"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRenderURLAppliesExternalScript(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><body style="margin:0;background:#f00"><script src="/paint.js"></script></body>`))
	})
	mux.HandleFunc("/paint.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		w.Write([]byte(`document.body.style.background = "#00ff00";`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	data, err := RenderURL(context.Background(), server.URL, 96, 64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	want := color.RGBA{G: 255, A: 255}
	got := color.RGBAModel.Convert(img.At(20, 20))
	if got != want {
		t.Fatalf("pixel after external script = %v, want %v", got, want)
	}
}
