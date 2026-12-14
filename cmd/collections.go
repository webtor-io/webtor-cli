package cmd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/urfave/cli/v3"
	webtor "github.com/webtor-io/api-sdk-go"
	"github.com/webtor-io/webtor-cli/internal/exitcode"
	"github.com/webtor-io/webtor-cli/internal/render"
)

// maxCollectionAdd is the server's bound on ids per CollectionAdd call.
const maxCollectionAdd = 1000

var hexIDRe = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

func collectionsCmd() *cli.Command {
	return &cli.Command{
		Name:  "collections",
		Usage: "group library items into named collections (webtor.io accounts only)",
		Description: "A <collection> is its id or its name (exact first, then in any case).\n" +
			"An item may be in any number of collections; deleting a collection or\n" +
			"taking an item out of one never touches the library.\n\n" +
			"Put a whole section of the library into a collection:\n\n" +
			"   webtor library ls --type movies --limit 1000 | webtor collections add Kids",
		Action: collectionsList,
		Commands: []*cli.Command{
			{
				Name:   "ls",
				Usage:  "list the collections",
				Action: collectionsList,
			},
			{
				Name:      "create",
				Usage:     "create a collection (an existing name, in any case, is returned as is)",
				ArgsUsage: "<name>",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.Args().Len() != 1 {
						return exitcode.Usagef("usage: collections create <name>")
					}
					c, _, err := newClient(ctx, cmd)
					if err != nil {
						return err
					}
					col, err := c.CollectionCreate(ctx, cmd.Args().First())
					if err != nil {
						return noCollections(err)
					}
					if cmd.Bool("json") {
						return render.JSON(os.Stdout, col)
					}
					_, _ = fmt.Fprintf(os.Stderr, "collection %s: %s, %s\n", col.Name, col.ID, itemCount(col.ItemsCount))
					return nil
				},
			},
			{
				Name:      "rename",
				Usage:     "rename a collection",
				ArgsUsage: "<collection> <new-name>",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.Args().Len() != 2 {
						return exitcode.Usagef("usage: collections rename <collection> <new-name>")
					}
					c, col, err := collectionArg(ctx, cmd)
					if err != nil {
						return err
					}
					col, err = c.CollectionRename(ctx, col.ID, cmd.Args().Get(1))
					if err != nil {
						return err
					}
					if cmd.Bool("json") {
						return render.JSON(os.Stdout, col)
					}
					_, _ = fmt.Fprintf(os.Stderr, "renamed to %s\n", col.Name)
					return nil
				},
			},
			{
				// delete, not rm: next to remove, `collections rm Kids <id>`
				// would delete the collection.
				Name:      "delete",
				Usage:     "delete a collection; its items stay in the library",
				ArgsUsage: "<collection>",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.Args().Len() != 1 {
						return exitcode.Usagef("usage: collections delete <collection> (to take items out: collections remove <collection> <id>...)")
					}
					c, col, err := collectionArg(ctx, cmd)
					if err != nil {
						return err
					}
					if err := c.CollectionDelete(ctx, col.ID); err != nil {
						return err
					}
					_, _ = fmt.Fprintf(os.Stderr, "deleted %s; the library keeps its %s\n", col.Name, itemCount(col.ItemsCount))
					return nil
				},
			},
			{
				Name:      "add",
				Usage:     "put library items into a collection (ids from the arguments or stdin)",
				ArgsUsage: "<collection> [<id>...]",
				Description: "Without ids, reads them from stdin: the first field of each line that is\n" +
					"40 hex, so `webtor library ls` output pipes in as is:\n\n" +
					"   webtor library ls --type movies --limit 1000 | webtor collections add Kids\n\n" +
					"Ids that are not in the library are listed on stderr (exit code 5).\n" +
					"The collection must exist: `webtor collections create <name>`.",
				Action: collectionsAdd,
			},
			{
				Name:      "remove",
				Usage:     "take items out of a collection; they stay in the library",
				ArgsUsage: "<collection> <id>...",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					args := cmd.Args().Slice()
					if len(args) < 2 {
						return exitcode.Usagef("usage: collections remove <collection> <id>...")
					}
					c, col, err := collectionArg(ctx, cmd)
					if err != nil {
						return err
					}
					missing := 0
					for _, raw := range args[1:] {
						rid := extractResourceID(raw)
						err := c.CollectionRemove(ctx, col.ID, rid)
						switch {
						case webtor.IsNotFound(err):
							missing++
							_, _ = fmt.Fprintf(os.Stderr, "not in %s: %s\n", col.Name, rid)
						case err != nil:
							return err
						}
					}
					if missing > 0 {
						return &webtor.Error{Code: webtor.CodeNotFound,
							Message: fmt.Sprintf("%d of %d ids were not in %s", missing, len(args)-1, col.Name)}
					}
					_, _ = fmt.Fprintf(os.Stderr, "removed %d from %s\n", len(args)-1, col.Name)
					return nil
				},
			},
		},
	}
}

// collectionsList is `collections` and `collections ls`. Any argument is an
// error, so a mistyped subcommand (`collections rm Kids`) does not pass for
// a listing.
func collectionsList(ctx context.Context, cmd *cli.Command) error {
	if cmd.Args().Present() {
		return exitcode.Usagef("unexpected argument %q (see webtor collections --help)", cmd.Args().First())
	}
	c, _, err := newClient(ctx, cmd)
	if err != nil {
		return err
	}
	resp, err := c.CollectionList(ctx)
	if err != nil {
		return noCollections(err)
	}
	if cmd.Bool("json") {
		return render.JSON(os.Stdout, resp)
	}
	rows := make([][]string, 0, len(resp.Items))
	for _, col := range resp.Items {
		rows = append(rows, []string{col.ID, fmt.Sprint(col.ItemsCount), col.CreatedAt.Format("2006-01-02"), col.Name})
	}
	render.Table(os.Stdout, []string{"ID", "ITEMS", "CREATED", "NAME"}, rows)
	return nil
}

func collectionsAdd(ctx context.Context, cmd *cli.Command) error {
	args := cmd.Args().Slice()
	if len(args) == 0 {
		return exitcode.Usagef("usage: collections add <collection> [<id>...] (or pipe the ids to stdin)")
	}
	var ids []string
	for _, raw := range args[1:] {
		ids = append(ids, extractResourceID(raw))
	}
	// stdin only when no id is in the arguments, so a stray pipe is never
	// drained.
	if len(ids) == 0 && !render.IsTTY(os.Stdin) {
		var err error
		if ids, err = stdinIDs(os.Stdin); err != nil {
			return err
		}
	}
	if len(ids) == 0 {
		return exitcode.Usagef("no ids to add: pass them after the collection, or pipe lines that start with one (webtor library ls … | webtor collections add %s)", args[0])
	}
	c, col, err := collectionArg(ctx, cmd)
	if err != nil {
		return err
	}
	res, err := addBatches(ids, func(batch []string) (*webtor.CollectionItemsResponse, error) {
		return c.CollectionAdd(ctx, col.ID, batch...)
	})
	if err != nil {
		if res.Added > 0 {
			_, _ = fmt.Fprintf(os.Stderr, "added %d to %s before the error; adding again is safe\n", res.Added, col.Name)
		}
		return err
	}
	if cmd.Bool("json") {
		if err := render.JSON(os.Stdout, res); err != nil {
			return err
		}
	} else {
		for _, id := range res.NotInLibrary {
			_, _ = fmt.Fprintf(os.Stderr, "not in the library: %s\n", id)
		}
		_, _ = fmt.Fprintf(os.Stderr, "added %d to %s, now %s\n", res.Added, col.Name, itemCount(res.ItemsCount))
	}
	if n := len(res.NotInLibrary); n > 0 {
		return &webtor.Error{Code: webtor.CodeNotFound,
			Message: fmt.Sprintf("%d of the ids are not in the library: add them first (webtor library add <id>)", n)}
	}
	return nil
}

// addBatches sends each id once, in batches the server accepts, and sums
// the answers: Added adds up, ItemsCount is the last answer's, NotInLibrary
// collects. On an error the sum so far comes with it.
func addBatches(ids []string, add func([]string) (*webtor.CollectionItemsResponse, error)) (*webtor.CollectionItemsResponse, error) {
	// The server dedupes within a request only: a repeat in a later batch
	// would come back in NotInLibrary once per batch.
	seen := map[string]bool{}
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
		dup := seen[id]
		seen[id] = true
		return dup
	})
	sum := &webtor.CollectionItemsResponse{NotInLibrary: []string{}}
	for batch := range slices.Chunk(ids, maxCollectionAdd) {
		res, err := add(batch)
		if err != nil {
			return sum, err
		}
		sum.Added += res.Added
		sum.ItemsCount = res.ItemsCount
		sum.NotInLibrary = append(sum.NotInLibrary, res.NotInLibrary...)
	}
	return sum, nil
}

// stdinIDs reads ids one per line: the first field of each line, when it is
// 40 hex. Anything else is skipped — a table header, a blank line.
func stdinIDs(r io.Reader) ([]string, error) {
	var ids []string
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, math.MaxInt) // any line length; the default stops at 64 KiB
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) > 0 && hexIDRe.MatchString(f[0]) {
			ids = append(ids, strings.ToLower(f[0]))
		}
	}
	return ids, sc.Err()
}

// collectionArg resolves the first argument to one of the account's
// collections.
func collectionArg(ctx context.Context, cmd *cli.Command) (*webtor.Client, *webtor.Collection, error) {
	c, _, err := newClient(ctx, cmd)
	if err != nil {
		return nil, nil, err
	}
	col, err := resolveCollection(ctx, c, cmd.Args().First())
	return c, col, err
}

// resolveCollection finds a collection by id or name with one CollectionList.
// An unknown one is not_found (exit code 5); nothing is ever created.
func resolveCollection(ctx context.Context, c *webtor.Client, arg string) (*webtor.Collection, error) {
	resp, err := c.CollectionList(ctx)
	if err != nil {
		return nil, noCollections(err)
	}
	if col := findCollection(resp.Items, arg); col != nil {
		return col, nil
	}
	return nil, &webtor.Error{Code: webtor.CodeNotFound,
		Message: fmt.Sprintf("no collection %q — make one with: webtor collections create %q", arg, arg)}
}

// noCollections says why GET or POST /collections is not_found: the server
// answers neither with a 404, so the route is missing — a web-ui from before
// collections. Its bare 404 would read as a missing collection.
func noCollections(err error) error {
	if webtor.IsNotFound(err) {
		return &webtor.Error{Code: webtor.CodeNotFound,
			Message: "this server has no collections: its web-ui predates them"}
	}
	return err
}

// findCollection picks arg's collection: by id, else by exact name, else by
// name in any case.
func findCollection(list []webtor.Collection, arg string) *webtor.Collection {
	for _, match := range []func(webtor.Collection) bool{
		func(c webtor.Collection) bool { return c.ID == arg },
		func(c webtor.Collection) bool { return c.Name == arg },
		// the server's key: strings.ToLower, not EqualFold's folding, which
		// matches two collections the server keeps apart (σ and ς)
		func(c webtor.Collection) bool { return strings.ToLower(c.Name) == strings.ToLower(arg) },
	} {
		if i := slices.IndexFunc(list, match); i >= 0 {
			return &list[i]
		}
	}
	return nil
}

// itemCount is "1 item" or "N items".
func itemCount(n int) string {
	if n == 1 {
		return "1 item"
	}
	return fmt.Sprintf("%d items", n)
}
