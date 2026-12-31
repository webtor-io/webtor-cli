package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	webtor "github.com/webtor-io/api-sdk-go"
)

// TestResolveContent goes through what a content argument may be. The fake
// answers as rest-api does: directories are in the flat listing, and an
// export by anything but an id is a 400.
func TestResolveContent(t *testing.T) {
	id := func(c string) string { return strings.Repeat(c, 40) }
	items := []webtor.ListItem{
		{ID: id("0"), Name: "Show", Path: "/Show", Type: webtor.ListTypeDirectory},
		{ID: id("1"), Name: "Extras", Path: "/Show/Extras", Type: webtor.ListTypeDirectory},
		{ID: id("2"), Name: "info.txt", Path: "/Show/Extras/info.txt", Type: webtor.ListTypeFile},
		{ID: id("3"), Name: "cover.jpg", Path: "/Show/cover.jpg", Type: webtor.ListTypeFile},
		{ID: id("4"), Name: "info.txt", Path: "/Show/info.txt", Type: webtor.ListTypeFile},
		{ID: id("5"), Name: "Show", Path: "/Show/Extras/Show", Type: webtor.ListTypeFile},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/list") {
			_ = json.NewEncoder(w).Encode(webtor.ListResponse{Items: items, Count: len(items)})
			return
		}
		cid := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		for _, it := range items {
			if it.ID == cid {
				_ = json.NewEncoder(w).Encode(webtor.ExportResponse{Source: it})
				return
			}
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"failed to parse content id"}`))
	}))
	defer srv.Close()
	b, err := webtor.Direct(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c, err := webtor.New(b)
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct{ name, arg, path, err string }{
		{name: "id", arg: id("3"), path: "/Show/cover.jpg"},
		{name: "full path", arg: "/Show/info.txt", path: "/Show/info.txt"},
		{name: "path without the leading slash", arg: "Show/info.txt", path: "/Show/info.txt"},
		{name: "file name", arg: "cover.jpg", path: "/Show/cover.jpg"},
		{name: "directory name", arg: "Extras", path: "/Show/Extras"},
		{name: "a path at the root wins over the same name deeper", arg: "Show", path: "/Show"},
		{name: "a name two files have", arg: "info.txt", err: "2 items are named"},
		{name: "a path is not matched by its last part", arg: "/cover.jpg", err: "no file or directory"},
		{name: "unknown name", arg: "nope.mkv", err: "no file or directory"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			item, _, err := resolveContent(context.Background(), c, id("f"), tt.arg)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("err = %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if item.Path != tt.path {
				t.Fatalf("path = %q, want %q", item.Path, tt.path)
			}
		})
	}
}
