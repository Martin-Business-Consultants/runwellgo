package media

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/Martin-Business-Consultants/runwellgo/internal/plugin"
)

// Folder is a folder in a client's library, inside another (ParentID) or
// at the top (0). Hidden: kept from the client, by itself.
type Folder struct {
	ID, ClientID, ParentID int64
	Name                   string
	Hidden                 bool
}

// Asset is what the library knows of a file beyond the file: its sheet's
// details. One row per document, made the first time one is set.
type Asset struct {
	Title, AltText, Caption, Credit string
}

// File is one of the core's documents in a library, with its folder and
// details.
type File struct {
	ID          int64
	Rec         map[string]any // the document, as Records reads it
	ClientID    int64
	Filename    string
	ContentType string
	Size        int64
	Visible     bool // client_visible: shared with the client
	InPortal    bool // shared, and what it's on shows in their portal
	CreatedAt   string
	// FolderID is the folder it sits in (0: the top); SharedBeforeLock,
	// that a lock unshared it and unlocking shares it again.
	FolderID         int64
	SharedBeforeLock bool
	placed           bool // it has a placement row
	Asset            *Asset
}

// Title is what the library shows it as: its title, else its file name.
func (f *File) Title() string {
	if f.Asset != nil && f.Asset.Title != "" {
		return f.Asset.Title
	}
	return f.Filename
}

// ---- reading -------------------------------------------------------------------

// maxFiles is the most documents read at once: a library, or every one.
const maxFiles = 5000

// loadFolders are the folders of a client's library (every library's for
// 0), by name.
func loadFolders(ctx context.Context, api *plugin.API, clientID int64) ([]*Folder, error) {
	q, args := `SELECT id, client_id, COALESCE(parent_id, 0), name, hidden FROM media_folders`, []any{}
	if clientID != 0 {
		q, args = q+` WHERE client_id = ?`, append(args, clientID)
	}
	rows, err := api.Query(ctx, q+` ORDER BY lower(name), id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Folder{}
	for rows.Next() {
		f := &Folder{}
		if err := rows.Scan(&f.ID, &f.ClientID, &f.ParentID, &f.Name, &f.Hidden); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// loadFiles reads documents (Records, q's filters) with where each sits
// and its details.
func loadFiles(ctx context.Context, api *plugin.API, q plugin.Query) ([]*File, error) {
	q.Type = "Document"
	if q.Limit == 0 {
		q.Limit = maxFiles
	}
	recs, err := api.Records(ctx, q)
	if err != nil {
		return nil, err
	}
	files := make([]*File, 0, len(recs))
	byID := map[int64]*File{}
	for _, r := range recs {
		id, _ := num(r["id"])
		size, _ := num(r["byte_size"])
		f := &File{ID: id, Rec: r, Filename: str(r["filename"]), ContentType: str(r["content_type"]), Size: size,
			Visible: r["client_visible"] == true, InPortal: r["in_portal"] == true, CreatedAt: str(r["created_at"])}
		if c, ok := r["client"].(map[string]any); ok {
			f.ClientID, _ = num(c["id"])
		}
		files = append(files, f)
		byID[id] = f
	}
	ids := make([]any, 0, len(files))
	for _, f := range files {
		ids = append(ids, f.ID)
	}
	// A chunk at a time, within SQLite's limit on arguments.
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		in := strings.TrimSuffix(strings.Repeat("?, ", len(chunk)), ", ")
		if err := scanRows(ctx, api, `SELECT document_id, folder_id, shared_before_lock FROM media_placements WHERE document_id IN (`+in+`)`, chunk, func(r *sql.Rows) error {
			var doc, folder int64
			var shared bool
			if err := r.Scan(&doc, &folder, &shared); err != nil {
				return err
			}
			if f := byID[doc]; f != nil {
				f.FolderID, f.SharedBeforeLock, f.placed = folder, shared, true
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if err := scanRows(ctx, api, `SELECT document_id, COALESCE(title, ''), COALESCE(alt_text, ''), COALESCE(caption, ''), COALESCE(credit, '') FROM media_assets WHERE document_id IN (`+in+`)`, chunk, func(r *sql.Rows) error {
			var doc int64
			a := &Asset{}
			if err := r.Scan(&doc, &a.Title, &a.AltText, &a.Caption, &a.Credit); err != nil {
				return err
			}
			if f := byID[doc]; f != nil {
				f.Asset = a
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return files, nil
}

func scanRows(ctx context.Context, api *plugin.API, q string, args []any, fn func(*sql.Rows) error) error {
	rows, err := api.Query(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ---- a library ---------------------------------------------------------------

// Library is a client's library: every file the core keeps for them, in
// its folders. Staff see it all; the client's view (clientView) is only
// what's shared, in folders not kept from them.
type Library struct {
	ClientID   int64
	ClientName string
	Client     map[string]any // its agent ref
	Folders    []*Folder      // by name
	Files      []*File        // newest first
	byID       map[int64]*Folder
	clientView bool
	counts     map[int64]int // files right in each folder (0: the top), read once
}

// loadLibrary reads a client's library ("Client:12" must be there), or the
// client's view of it.
func loadLibrary(ctx context.Context, api *plugin.API, clientID int64, clientView bool) (*Library, error) {
	client, err := api.Record(ctx, fmt.Sprintf("Client:%d", clientID))
	if err != nil {
		return nil, err
	}
	folders, err := loadFolders(ctx, api, clientID)
	if err != nil {
		return nil, err
	}
	q := plugin.Query{ClientID: clientID}
	if clientView {
		q.Status = "shared"
	}
	files, err := loadFiles(ctx, api, q)
	if err != nil {
		return nil, err
	}
	l := &Library{ClientID: clientID, ClientName: str(client["name"]), Client: agentRef(client), Files: files, clientView: clientView}
	l.setFolders(folders)
	if clientView {
		// The client sees only the folders not kept from them.
		shown := []*Folder{}
		for _, f := range folders {
			if !l.Locked(f) {
				shown = append(shown, f)
			}
		}
		l.setFolders(shown)
	}
	// A file placed in a folder that isn't there (or isn't shown) sits at
	// the top: the client finds it there rather than not at all.
	for _, f := range l.Files {
		if f.FolderID != 0 && l.byID[f.FolderID] == nil {
			f.FolderID = 0
		}
	}
	return l, nil
}

func (l *Library) setFolders(folders []*Folder) {
	l.Folders = folders
	l.byID = map[int64]*Folder{}
	for _, f := range folders {
		l.byID[f.ID] = f
	}
}

// Folder is one of its folders by id, nil when it has none.
func (l *Library) Folder(id int64) *Folder { return l.byID[id] }

// FoldersIn are the folders right inside parent (nil: the top).
func (l *Library) FoldersIn(parent *Folder) []*Folder {
	pid := folderID(parent)
	out := []*Folder{}
	for _, f := range l.Folders {
		if f.ParentID == pid || (pid == 0 && l.byID[f.ParentID] == nil) {
			out = append(out, f)
		}
	}
	return out
}

// FilesIn are the files right in a folder (nil: the top).
func (l *Library) FilesIn(folder *Folder) []*File {
	id := folderID(folder)
	out := []*File{}
	for _, f := range l.Files {
		if f.FolderID == id {
			out = append(out, f)
		}
	}
	return out
}

func folderID(f *Folder) int64 {
	if f == nil {
		return 0
	}
	return f.ID
}

// CountIn is how many files sit right in a folder (nil: the top), counted
// once for the whole library.
func (l *Library) CountIn(folder *Folder) int {
	if l.counts == nil {
		l.counts = map[int64]int{}
		for _, f := range l.Files {
			l.counts[f.FolderID]++
		}
	}
	return l.counts[folderID(folder)]
}

// TotalIn is how many files a folder holds, its folders' included.
func (l *Library) TotalIn(folder *Folder) int {
	n := 0
	for _, id := range l.SubtreeIDs(folder) {
		n += l.CountIn(l.byID[id])
	}
	return n
}

// Shown is whether the client's view shows a folder: only when something
// shared is in it, however deep. Staff see every one.
func (l *Library) Shown(folder *Folder) bool { return !l.clientView || l.TotalIn(folder) > 0 }

// Chain is the folder and every folder above it, the top one first.
func (l *Library) Chain(folder *Folder) []*Folder {
	var list []*Folder
	for f := folder; f != nil && len(list) < 50; f = l.byID[f.ParentID] {
		list = append([]*Folder{f}, list...)
	}
	return list
}

// Path is "Photos / Summer": the folder's names from the top.
func (l *Library) Path(folder *Folder) string {
	names := []string{}
	for _, f := range l.Chain(folder) {
		names = append(names, f.Name)
	}
	return strings.Join(names, " / ")
}

// Locked is whether a folder is kept from the client, by itself or by a
// folder above it.
func (l *Library) Locked(folder *Folder) bool {
	for _, f := range l.Chain(folder) {
		if f.Hidden {
			return true
		}
	}
	return false
}

// FileLocked is whether a file sits in a folder kept from the client,
// however far up the lock is.
func (l *Library) FileLocked(f *File) bool {
	folder := l.byID[f.FolderID]
	return folder != nil && l.Locked(folder)
}

// SubtreeIDs are the folder's id and every folder's inside it, however
// deep (0 for the top: the whole library).
func (l *Library) SubtreeIDs(folder *Folder) []int64 {
	if folder == nil {
		ids := []int64{0}
		for _, f := range l.Folders {
			ids = append(ids, f.ID)
		}
		return ids
	}
	ids, frontier := []int64{folder.ID}, []int64{folder.ID}
	for len(frontier) > 0 && len(ids) < 10_000 {
		var next []int64
		for _, f := range l.Folders {
			if slices.Contains(frontier, f.ParentID) {
				next = append(next, f.ID)
			}
		}
		ids, frontier = append(ids, next...), next
	}
	return ids
}

// Empty is whether nothing is in a folder: no folders, no files.
func (l *Library) Empty(folder *Folder) bool {
	for _, f := range l.Folders {
		if f.ParentID == folder.ID {
			return false
		}
	}
	return l.CountIn(folder) == 0
}

// Summary is "3 files · 2 folders": what's right in a folder, as opening
// it shows.
func (l *Library) Summary(folder *Folder) string {
	s := pluralize(l.CountIn(folder), "file")
	if n := len(l.FoldersIn(folder)); n > 0 {
		s += " · " + pluralize(n, "folder")
	}
	return s
}

// FolderOptions are where a file can go: the top, then each folder by its
// path.
func (l *Library) FolderOptions() []map[string]any {
	out := make([]map[string]any, 0, len(l.Folders))
	for _, f := range l.Folders {
		out = append(out, map[string]any{"id": f.ID, "path": l.Path(f), "parent_id": nullID(f.ParentID)})
	}
	slices.SortFunc(out, func(a, b map[string]any) int {
		return cmp.Compare(strings.ToLower(str(a["path"])), strings.ToLower(str(b["path"])))
	})
	return out
}

// ---- kinds and the toolbar --------------------------------------------------------

// kinds are the kinds of file, in the toolbar's order.
var kinds = [][2]string{{"image", "Images"}, {"video", "Videos"}, {"audio", "Audio"}, {"document", "Documents"}, {"other", "Other"}}

var (
	documentTypes = regexp.MustCompile(`^(text/|application/(pdf|msword|rtf|vnd\.ms-|vnd\.openxmlformats|vnd\.oasis\.opendocument|vnd\.apple\.))`)
	// What a browser shows in place: images (not SVG, which is served as a
	// download), PDFs, video and audio.
	imageTypes = regexp.MustCompile(`^image/(png|jpeg|pjpeg|gif|webp|avif|bmp|x-icon|vnd\.microsoft\.icon|apng)$`)
	videoTypes = regexp.MustCompile(`^video/(mp4|webm|ogg|quicktime)$`)
	audioTypes = regexp.MustCompile(`^audio/(mpeg|mp3|mp4|aac|ogg|wav|x-wav|webm|flac|x-m4a)$`)
)

func kindOf(contentType string) string {
	switch {
	case strings.HasPrefix(contentType, "image/"):
		return "image"
	case strings.HasPrefix(contentType, "video/"):
		return "video"
	case strings.HasPrefix(contentType, "audio/"):
		return "audio"
	case documentTypes.MatchString(contentType):
		return "document"
	}
	return "other"
}

// previewOf is how a file's sheet shows it: image, pdf, video, audio, or
// "" (its type, as a card).
func previewOf(contentType string) string {
	switch {
	case imageTypes.MatchString(contentType):
		return "image"
	case contentType == "application/pdf":
		return "pdf"
	case videoTypes.MatchString(contentType):
		return "video"
	case audioTypes.MatchString(contentType):
		return "audio"
	}
	return ""
}

func kindLabel(kind string) string {
	for _, k := range kinds {
		if k[0] == kind {
			return k[1]
		}
	}
	return ""
}

// Filter is what the toolbar asks for: a search (q) and one kind of file
// (kind; blank for all). Applied to files already read, as the library
// itself works.
type Filter struct {
	Query string
	Kind  string
	terms []string
}

func newFilter(req *plugin.Request) Filter {
	f := Filter{Query: squish(req.Query.Get("q"))}
	if kindLabel(req.Query.Get("kind")) != "" {
		f.Kind = req.Query.Get("kind")
	}
	f.terms = strings.Fields(strings.ToLower(f.Query))
	return f
}

// Searching is whether there's a search.
func (f Filter) Searching() bool { return f.Query != "" }

// Narrowed is whether a search or a kind narrows the files.
func (f Filter) Narrowed() bool { return f.Searching() || f.Kind != "" }

// Matches is whether names (a folder's, a library's) match the search;
// everything does without one.
func (f Filter) Matches(texts ...string) bool {
	for _, term := range f.terms {
		if !slices.ContainsFunc(texts, func(t string) bool { return strings.Contains(strings.ToLower(t), term) }) {
			return false
		}
	}
	return true
}

func (f Filter) searched(files []*File) []*File {
	if !f.Searching() {
		return files
	}
	out := []*File{}
	for _, file := range files {
		texts := []string{file.Filename}
		if a := file.Asset; a != nil {
			texts = append(texts, a.Title, a.AltText, a.Caption, a.Credit)
		}
		if f.Matches(texts...) {
			out = append(out, file)
		}
	}
	return out
}

// Apply is the files that match the search and the kind.
func (f Filter) Apply(files []*File) []*File {
	out := []*File{}
	for _, file := range f.searched(files) {
		if f.Kind == "" || kindOf(file.ContentType) == f.Kind {
			out = append(out, file)
		}
	}
	return out
}

// Counts is how many of the searched files are of each kind, and all of
// them ("").
func (f Filter) Counts(files []*File) map[string]int {
	found := f.searched(files)
	out := map[string]int{"": len(found)}
	for _, k := range kinds {
		out[k[0]] = 0
	}
	for _, file := range found {
		out[kindOf(file.ContentType)]++
	}
	return out
}
