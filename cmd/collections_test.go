package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	webtor "github.com/webtor-io/api-sdk-go"
	"github.com/webtor-io/webtor-cli/internal/testapi"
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
		// The server's key is strings.ToLower, which keeps a final sigma:
		// these two are distinct collections there, and only the second has
		// the argument's key; simple case folding would match the first.
		{"any case is the server's key", []webtor.Collection{{ID: idA, Name: "σειρες"}, {ID: idB, Name: "ΣΕΙΡΕΣ"}}, "Σειρεσ", idB},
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
		// longer than bufio.Scanner's default token
		strings.Repeat("x", 70000) + "\n" +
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

func TestAddBatchesSendsEachIDOnce(t *testing.T) {
	// 1500 lines of which 3 ids: an id repeated past a batch boundary
	// would be sent, and reported, once per batch.
	ids := make([]string, 1500)
	for i := range ids {
		ids[i] = fmt.Sprintf("%040x", i%3)
	}
	var sent [][]string
	res, err := addBatches(ids, func(b []string) (*webtor.CollectionItemsResponse, error) {
		sent = append(sent, b)
		return &webtor.CollectionItemsResponse{NotInLibrary: b[:1]}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || !slices.Equal(sent[0], ids[:3]) || len(res.NotInLibrary) != 1 {
		t.Errorf("sent %d batches, the first of %d ids; not in library %q", len(sent), len(sent[0]), res.NotInLibrary)
	}
}

func TestAddBatchesKeepsWhatWentInBeforeAnError(t *testing.T) {
	ids := make([]string, 1500)
	for i := range ids {
		ids[i] = fmt.Sprintf("%040x", i)
	}
	boom := errors.New("connection reset")
	res, err := addBatches(ids, func(b []string) (*webtor.CollectionItemsResponse, error) {
		if b[0] != ids[0] {
			return nil, boom
		}
		return &webtor.CollectionItemsResponse{Added: len(b), ItemsCount: len(b), NotInLibrary: []string{}}, nil
	})
	if !errors.Is(err, boom) || res == nil || res.Added != 1000 {
		t.Errorf("addBatches = %+v, %v; want Added 1000 and the error", res, err)
	}
}

// A batch refused after one went in: the error, and what went in before it.
// More than one batch takes more ids than a script can hold, so this runs
// Main in-process against the fake.
func TestAddReportsWhatWentInBeforeAnError(t *testing.T) {
	srv := httptest.NewServer(testapi.New("webui"))
	t.Cleanup(srv.Close)
	t.Setenv("WEBTOR_BACKEND", "webui")
	t.Setenv("WEBTOR_BASE_URL", srv.URL)
	t.Setenv("WEBTOR_API_KEY", testapi.ValidKey)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("WEBTOR_NO_KEYRING", "1")
	run := func(args ...string) (int, string) {
		f, err := os.CreateTemp(t.TempDir(), "stderr")
		if err != nil {
			t.Fatal(err)
		}
		defer func(old *os.File) { os.Stderr = old }(os.Stderr)
		os.Stderr = f
		code := Main(context.Background(), append([]string{"webtor"}, args...))
		b, _ := os.ReadFile(f.Name())
		return code, string(b)
	}
	run("collections", "create", "Kids")
	run("library", "add", testapi.SintelID)
	// nothing went in: nothing to report but the error
	if code, stderr := run("collections", "add", "Kids", "zz"); code == 0 || strings.Contains(stderr, "before the error") {
		t.Errorf("one batch refused: exit %d, stderr:\n%s", code, stderr)
	}
	// the first batch: Sintel and 999 ids not in the library; the second,
	// an id the server refuses
	args := []string{"collections", "add", "Kids", testapi.SintelID}
	for i := range 999 {
		args = append(args, fmt.Sprintf("%040x", i+1))
	}
	code, stderr := run(append(args, "zz")...)
	if code == 0 || !strings.Contains(stderr, "added 1 to Kids before the error; adding again is safe") ||
		!strings.Contains(stderr, "resource_ids[0] is not a resource id") {
		t.Errorf("exit %d, stderr:\n%s", code, stderr)
	}
}
