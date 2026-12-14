package cmd

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	webtor "github.com/webtor-io/api-sdk-go"
)

func TestFindCollection(t *testing.T) {
	const idA, idB = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	// The server keeps names unique in any case; the lists below break that
	// on purpose to pin the order of the passes.
	list := []webtor.Collection{{ID: idA, Name: "kids"}, {ID: idB, Name: "Kids"}}
	for _, tc := range []struct {
		name string
		list []webtor.Collection
		arg  string
		want string // id, "" for none
	}{
		{"by id", list, idB, idB},
		{"exact name before any case", list, "Kids", idB},
		{"any case", list[:1], "KIDS", idA},
		{"id before a name that looks like it", []webtor.Collection{{ID: idA, Name: idB}, {ID: idB, Name: "x"}}, idB, idB},
		{"unknown", list, "Family", ""},
		{"empty", list, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			if c := findCollection(tc.list, tc.arg); c != nil {
				got = c.ID
			}
			if got != tc.want {
				t.Errorf("findCollection(%q) = %q, want %q", tc.arg, got, tc.want)
			}
		})
	}
}

func TestStdinIDs(t *testing.T) {
	const h = "08ada5a7a6183aae1e09d831df6748d566095a10"
	in := "RESOURCE                                  SIZE      ADDED       NAME\n" +
		h + "  734.0 MB  2026-01-02  movie.mkv\n" +
		"\n" +
		"  " + strings.ToUpper(h) + "\tindented, tab\n" +
		h + "0 forty-one hex\n" +
		"movie.mkv " + h + "\n" +
		"a71016d624820000000000000000000000000001"
	got, err := stdinIDs(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{h, h, "a71016d624820000000000000000000000000001"}
	if !slices.Equal(got, want) {
		t.Errorf("stdinIDs = %q, want %q", got, want)
	}
}

func TestAddBatches(t *testing.T) {
	ids := make([]string, 2500)
	for i := range ids {
		ids[i] = fmt.Sprintf("%040x", i)
	}
	var sizes []int
	res, err := addBatches(ids, func(b []string) (*webtor.CollectionItemsResponse, error) {
		sizes = append(sizes, len(b))
		// every batch: one id not in the library, the rest new
		return &webtor.CollectionItemsResponse{Added: len(b) - 1, ItemsCount: len(sizes) * 10, NotInLibrary: b[:1]}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sizes, []int{1000, 1000, 500}) {
		t.Errorf("batch sizes = %v", sizes)
	}
	if res.Added != 2497 || res.ItemsCount != 30 || !slices.Equal(res.NotInLibrary, []string{ids[0], ids[1000], ids[2000]}) {
		t.Errorf("sum = %+v", res)
	}
}
