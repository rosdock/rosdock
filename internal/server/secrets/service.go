package secrets

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/server/audit"
	"github.com/rosdock/rosdock/internal/server/commitmsg"
	"github.com/rosdock/rosdock/internal/server/keys"
	"github.com/rosdock/rosdock/internal/server/repo"
	"github.com/rosdock/rosdock/internal/server/store"
)

// The values of ROSDOCK_SECRETS_REPO_MODE (prompt 6.8).
const (
	ModeOff       = "off"
	ModeEncrypted = "encrypted"
	ModePlaintext = "plaintext"
)

// States of the encryption, translated by the UI.
const (
	StateOff         = "off"         // ROSDOCK_SECRETS_REPO_MODE is not "encrypted"
	StateNone        = "none"        // no key yet: somebody has to create it
	StateKeyMissing  = "key_missing" // no key, but the repository has encrypted files
	StateClassic     = "classic"     // only a classic identity: can decrypt, never encrypt
	StateUnconfirmed = "unconfirmed" // nobody confirmed a backup of the key yet
	StateReady       = "ready"
)

// States of a file that has to be encrypted.
const (
	FileEncrypted  = "encrypted"
	FilePlain      = "plain"      // not encrypted at all
	FilePartly     = "partly"     // encrypted, but with readable values
	FileOutdated   = "outdated"   // encrypted for others than the accepted recipients
	FileUnreadable = "unreadable" // not for rosdock's key
	FileForeign    = "foreign"    // with something other than age, or with rules of its own
	FileInvalid    = "invalid"    // not a plain file of the repository, or too large to read
)

const (
	// MaxRecipients bounds who can decrypt; every one makes every file about 4 KB longer.
	MaxRecipients = 10
	// MaxNameRunes is the longest name of a recipient.
	MaxNameRunes = 64
	// maxRepoFiles bounds the files a change or a list looks at.
	maxRepoFiles = 5_000
	// kvConfirmed holds the recipient id of the key whose backup somebody confirmed.
	kvConfirmed = "secrets.key_backed_up"
	// changeTimeout bounds a change that runs on without its request.
	changeTimeout = 5 * time.Minute
)

// Errors of the actions.
var (
	ErrOff        = errors.New("secrets: encryption is off")
	ErrExists     = errors.New("secrets: there is a key already")
	ErrKeyMissing = errors.New("secrets: the repository has encrypted files, but their key is missing")
	ErrRemote     = errors.New("secrets: the Git remote was not fetched")
	ErrNotReady   = errors.New("secrets: no confirmed key")
	ErrChanged    = errors.New("secrets: the recipients changed meanwhile")
	ErrOwn        = errors.New("secrets: the key of rosdock itself cannot be removed or left out")
	ErrName       = errors.New("secrets: invalid name")
	ErrDuplicate  = errors.New("secrets: this key or name is there already")
	ErrTooMany    = errors.New("secrets: too many keys")
	ErrUnknown    = errors.New("secrets: no such key")
	ErrFile       = errors.New("secrets: no such file to encrypt")
	ErrUndecided  = errors.New("secrets: the changed recipients must be decided first")
)

// FileError is an error of one file of the repository.
type FileError struct {
	Path string
	Err  error
}

func (e *FileError) Error() string { return e.Path + ": " + e.Err.Error() }

func (e *FileError) Unwrap() error { return e.Err }

// Options for New.
type Options struct {
	Mode     string
	DataDir  string
	KeyValue string // the key from a variable, "" for the file in the data directory
	Sops     *Sops
	Repo     *repo.Repo
	DB       *store.DB
	Audit    *audit.Log
	Msgs     *commitmsg.Messages
	Log      *slog.Logger
	Hide     func(values ...string) // hides values in the log
	Now      func() time.Time
	OnChange func()
}

// Service is the encryption of the repository.
type Service struct {
	o  Options
	mu sync.Mutex // one action at a time
	// key changes only under mu; stateMu lets the pages read it meanwhile.
	stateMu sync.Mutex
	key     *Key
	config  configCache
}

// configCache are the recipients of .sops.yaml in one commit.
type configCache struct {
	commit     string
	recipients []string
	err        error
}

// New loads the key and checks it against the repository. With encrypted files but no key the
// start is aborted: a new key could never read them (prompt 6.8).
func New(ctx context.Context, o Options) (*Service, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Hide == nil {
		o.Hide = func(...string) {}
	}
	s := &Service{o: o}
	if o.Mode != ModeEncrypted {
		return s, nil
	}
	k, err := LoadKey(o.DataDir, o.KeyValue)
	if err != nil {
		return nil, err
	}
	if k != nil {
		o.Hide(k.Identities()...)
		s.key = k
		return s, nil
	}
	n, err := countEncrypted(ctx, o.Repo.Head())
	if err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrKeyMissing
	}
	return s, nil
}

func (s *Service) currentKey() *Key {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.key
}

// envFiles reads every file of the commit that has to be encrypted. problems are those that it
// cannot read, such as a link or a file that is too large: they are shown, never left out.
func envFiles(ctx context.Context, snap *repo.Snapshot) (files map[string][]byte, problems []string, err error) {
	n := 0
	files, bad, err := snap.ReadFiles(ctx, func(p string) bool {
		if !MustEncrypt(p) || n >= maxRepoFiles {
			return false
		}
		n++
		return true
	})
	for p := range bad {
		problems = append(problems, clip(p))
	}
	slices.Sort(problems)
	return files, problems, err
}

// strayConfigs lists the settings files of sops in a commit that rosdock does not check.
func strayConfigs(ctx context.Context, snap *repo.Snapshot) ([]string, error) {
	n := 0
	files, bad, err := snap.ReadFiles(ctx, func(p string) bool {
		if !StrayConfig(p) || n >= maxRepoFiles {
			return false
		}
		n++
		return true
	})
	if err != nil {
		return nil, err
	}
	out := []string{}
	for p := range files {
		out = append(out, clip(p))
	}
	for p := range bad {
		out = append(out, clip(p))
	}
	slices.Sort(out)
	return out, nil
}

func countEncrypted(ctx context.Context, snap *repo.Snapshot) (int, error) {
	files, _, err := envFiles(ctx, snap)
	n := 0
	for _, b := range files {
		if Encrypted(b) {
			n++
		}
	}
	return n, err
}

// Recipient is somebody who can decrypt.
type Recipient struct {
	Key     string    `json:"key"`
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Own     bool      `json:"own"`     // the key of this server
	Refused bool      `json:"refused"` // a classic key or none at all: never accepted (D-27)
	Added   time.Time `json:"added,omitzero"`
	AddedBy string    `json:"added_by,omitempty"`
}

// File is a file of the repository that has to be encrypted.
type File struct {
	Path  string `json:"path"`
	State string `json:"state"`
	// Readable: everybody who can read the repository can read a value or a comment of it,
	// also when it is encrypted another way.
	Readable bool `json:"readable"`
}

// Result names what an action on the recipients could not do.
type Result struct {
	// Skipped are encrypted files that rosdock could not encrypt again: whoever could open them
	// before still can.
	Skipped []string `json:"skipped"`
}

// Review are recipients in .sops.yaml that differ from the accepted ones (architecture 6.3).
type Review struct {
	Added   []Recipient `json:"added"`
	Removed []Recipient `json:"removed"`
	// Problem is "foreign" or "invalid": rosdock cannot use the file, and somebody has to
	// correct it in the repository.
	Problem string `json:"problem,omitempty"`
}

// Status is the page of the encryption. It holds public keys only.
type Status struct {
	Mode       string      `json:"mode"`
	State      string      `json:"state"`
	KeySource  string      `json:"key_source,omitempty"`
	Classic    bool        `json:"classic"` // the key also holds a classic identity (R-19)
	Recipients []Recipient `json:"recipients"`
	Review     *Review     `json:"review,omitempty"`
	Files      []File      `json:"files"`
	// StrayConfigs are settings files of sops besides ConfigPath, which rosdock does not check;
	// somebody has to delete them.
	StrayConfigs []string `json:"stray_configs"`
}

// trusted are the accepted recipients.
func (s *Service) trusted(ctx context.Context) ([]Recipient, error) {
	rows, err := s.o.DB.Read().QueryContext(ctx, `SELECT recipient, name, added, added_by FROM trusted_recipients ORDER BY added, name, recipient`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	own := s.own()
	out := []Recipient{}
	for rows.Next() {
		var r Recipient
		var added string
		if err := rows.Scan(&r.Key, &r.Name, &added, &r.AddedBy); err != nil {
			return nil, err
		}
		r.ID, r.Own = ID(r.Key), r.Key == own
		r.Added, _ = store.ParseTime(added)
		out = append(out, r)
	}
	return out, rows.Err()
}

// own is the recipient of the server's key, "" without one.
func (s *Service) own() string {
	if k := s.currentKey(); k != nil {
		return k.own
	}
	return ""
}

func keysOf(list []Recipient) []string {
	out := make([]string, 0, len(list))
	for _, r := range list {
		out = append(out, r.Key)
	}
	return sortedSet(out)
}

func (s *Service) confirmed(ctx context.Context, k *Key) (bool, error) {
	var v string
	err := s.o.DB.Read().QueryRowContext(ctx, `SELECT value FROM kv WHERE key = ?`, kvConfirmed).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil && v == ID(k.own), err
}

func (s *Service) state(ctx context.Context, k *Key, encrypted int) (string, error) {
	switch {
	case s.o.Mode != ModeEncrypted:
		return StateOff, nil
	case k == nil && encrypted > 0:
		return StateKeyMissing, nil
	case k == nil:
		return StateNone, nil
	case k.own == "":
		return StateClassic, nil
	}
	ok, err := s.confirmed(ctx, k)
	if err != nil {
		return "", err
	}
	if !ok {
		return StateUnconfirmed, nil
	}
	return StateReady, nil
}

// configRecipients reads the recipients of .sops.yaml in a commit.
func configRecipients(ctx context.Context, snap *repo.Snapshot) ([]string, error) {
	b, err := snap.ReadFile(ctx, ConfigPath)
	switch {
	case errors.Is(err, repo.ErrNotFound):
		return nil, nil
	case errors.Is(err, repo.ErrNotRegular) || errors.Is(err, repo.ErrTooLarge):
		return nil, ErrConfig
	case err != nil:
		return nil, err
	}
	return ParseConfig(b)
}

// inConfig is configRecipients of the head, read once per commit.
func (s *Service) inConfig(ctx context.Context) ([]string, error) {
	head := s.o.Repo.Head()
	if head == nil {
		return nil, nil
	}
	s.stateMu.Lock()
	c := s.config
	s.stateMu.Unlock()
	if c.commit == head.Commit {
		return c.recipients, c.err
	}
	list, err := configRecipients(ctx, head)
	if err == nil || errors.Is(err, ErrConfig) || errors.Is(err, ErrForeign) {
		s.stateMu.Lock()
		s.config = configCache{head.Commit, list, err}
		s.stateMu.Unlock()
	}
	return list, err
}

// problem names what is wrong with .sops.yaml; "" if err is another error or none.
func problem(err error) string {
	switch {
	case errors.Is(err, ErrForeign):
		return "foreign"
	case errors.Is(err, ErrConfig):
		return "invalid"
	}
	return ""
}

// asRecipient is a recipient as the repository names it.
func asRecipient(key, own string) Recipient {
	return Recipient{Key: clip(key), ID: ID(key), Own: key == own, Refused: CheckRecipient(key) != nil}
}

// differences compares the recipients of .sops.yaml with the accepted ones; nil if they are
// the same. A missing file is no change: rosdock writes it with its next one.
func (s *Service) differences(ctx context.Context, accepted []Recipient) (*Review, error) {
	r := &Review{Added: []Recipient{}, Removed: []Recipient{}}
	list, err := s.inConfig(ctx)
	if r.Problem = problem(err); r.Problem != "" {
		return r, nil
	}
	if err != nil || len(list) == 0 {
		return nil, err
	}
	have := keysOf(accepted)
	for _, x := range list {
		if !slices.Contains(have, x) {
			r.Added = append(r.Added, asRecipient(x, s.own()))
		}
	}
	for _, a := range accepted {
		if !slices.Contains(list, a.Key) {
			r.Removed = append(r.Removed, a)
		}
	}
	if len(r.Added)+len(r.Removed) == 0 {
		return nil, nil
	}
	return r, nil
}

// clip bounds a text from the repository that is shown.
func clip(s string) string {
	if s = strings.ToValidUTF8(s, "?"); len(s) > 4096 {
		s = strings.ToValidUTF8(s[:4096], "")
	}
	return s
}

// Pending reports whether a change of the recipients waits for a person.
func (s *Service) Pending(ctx context.Context) bool {
	_, accepted, err := s.ready(ctx)
	if err != nil {
		return false
	}
	r, err := s.differences(ctx, accepted)
	return err == nil && r != nil
}

// readable reports whether everybody can read a value or a comment of a file.
func readable(b []byte) bool {
	if Encrypted(b) {
		return Readable(b)
	}
	return hasValues(b)
}

// fileState says how a file stands that has to be encrypted; "" for one without any value.
func fileState(b []byte, k *Key, accepted []string) string {
	if !Encrypted(b) {
		if !hasValues(b) {
			return ""
		}
		return FilePlain
	}
	m, err := ReadMeta(b)
	switch {
	case err != nil:
		return FileForeign
	case k != nil && k.own != "" && !k.classic && !slices.Contains(m.Recipients, k.own):
		return FileUnreadable
	case m.Plain:
		return FilePartly
	case len(accepted) > 0 && !slices.Equal(m.Recipients, accepted):
		return FileOutdated
	}
	return FileEncrypted
}

// Status returns the page of the encryption.
func (s *Service) Status(ctx context.Context) (Status, error) {
	st := Status{Mode: s.o.Mode, Recipients: []Recipient{}, Files: []File{}}
	k := s.currentKey()
	files, problems, err := envFiles(ctx, s.o.Repo.Head())
	if err != nil {
		return st, err
	}
	if st.StrayConfigs, err = strayConfigs(ctx, s.o.Repo.Head()); err != nil {
		return st, err
	}
	encrypted := 0
	for _, b := range files {
		if Encrypted(b) {
			encrypted++
		}
	}
	if st.State, err = s.state(ctx, k, encrypted); err != nil {
		return st, err
	}
	if k != nil {
		st.KeySource, st.Classic = k.Source, k.classic
	}
	var accepted []string
	switch st.State {
	case StateReady:
		if st.Recipients, err = s.trusted(ctx); err != nil {
			return st, err
		}
		accepted = keysOf(st.Recipients)
		if st.Review, err = s.differences(ctx, st.Recipients); err != nil {
			return st, err
		}
	case StateUnconfirmed:
		if st.Recipients, st.Review, err = s.proposed(ctx, k); err != nil {
			return st, err
		}
	}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if state := fileState(files[p], k, accepted); state != "" {
			st.Files = append(st.Files, File{Path: p, State: state, Readable: readable(files[p])})
		}
	}
	for _, p := range problems {
		st.Files = append(st.Files, File{Path: p, State: FileInvalid})
	}
	slices.SortFunc(st.Files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	return st, nil
}

// proposed are the recipients that confirming the backup of the key accepts: rosdock's own key
// and those .sops.yaml names already, for example after a reinstall. A person sees and confirms
// them, so nothing is taken over silently (D-2).
func (s *Service) proposed(ctx context.Context, k *Key) ([]Recipient, *Review, error) {
	out := []Recipient{asRecipient(k.own, k.own)}
	list, err := s.inConfig(ctx)
	if p := problem(err); p != "" {
		return out, &Review{Added: []Recipient{}, Removed: []Recipient{}, Problem: p}, nil
	}
	for _, r := range list {
		if r != k.own {
			out = append(out, asRecipient(r, k.own))
		}
	}
	return out, nil, err
}

func detach(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), changeTimeout)
}

// CreateKey creates the age key of the server, when somebody asks for it in the UI. It never
// does while encrypted files exist, also not while a Git remote may still bring some.
func (s *Service) CreateKey(ctx context.Context, actor string) error {
	ctx, cancel := detach(ctx)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.o.Mode != ModeEncrypted {
		return ErrOff
	}
	if s.currentKey() != nil {
		return ErrExists
	}
	if s.o.Repo.Status().Remote {
		st, err := s.o.Repo.FetchNow(ctx)
		if err != nil || (st.State != repo.StateOK && st.State != repo.StateRejected) {
			return ErrRemote
		}
	}
	n, err := countEncrypted(ctx, s.o.Repo.Head())
	if err != nil {
		return err
	}
	if n > 0 {
		return ErrKeyMissing
	}
	identity, _, err := NewIdentity()
	if err != nil {
		return err
	}
	s.o.Hide(identity)
	if err := keys.Create(s.o.DataDir, KeyFile, []byte(identity+"\n")); err != nil {
		return err
	}
	k, err := LoadKey(s.o.DataDir, "")
	if err != nil {
		return err
	}
	s.stateMu.Lock()
	s.key = k
	s.stateMu.Unlock()
	s.changed()
	return s.record(ctx, audit.Info, audit.SecretsKeyCreated, actor, "", map[string]string{"key_id": ID(k.own)})
}

func (s *Service) changed() {
	if s.o.OnChange != nil {
		s.o.OnChange()
	}
}

func (s *Service) record(ctx context.Context, level audit.Level, code, actor, commit string, params map[string]string) error {
	return s.o.Audit.Record(ctx, audit.Entry{Level: level, Code: code, Actor: actor, Result: audit.OK, Commit: commit, Params: params})
}

// sameIDs compares what somebody saw with what is there now.
func sameIDs(shown []string, list []Recipient) bool {
	var ids []string
	for _, r := range list {
		ids = append(ids, r.ID)
	}
	return slices.Equal(sortedSet(shown), sortedSet(ids))
}

// acceptable refuses a set of recipients that can never be accepted.
func acceptable(list []Recipient, own string) error {
	if len(list) > MaxRecipients {
		return ErrTooMany
	}
	for _, r := range list {
		if err := CheckRecipient(r.Key); err != nil {
			return err
		}
	}
	if !slices.Contains(keysOf(list), own) {
		return ErrOwn
	}
	return nil
}

// ConfirmKey notes that the key was backed up and accepts the recipients that the page showed.
// From now on rosdock encrypts.
func (s *Service) ConfirmKey(ctx context.Context, shown []string, actor string) (Result, error) {
	ctx, cancel := detach(ctx)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.currentKey()
	switch st, err := s.state(ctx, k, 0); {
	case err != nil:
		return Result{}, err
	case st == StateOff:
		return Result{}, ErrOff
	case st != StateUnconfirmed:
		return Result{}, ErrNotReady
	}
	list, review, err := s.proposed(ctx, k)
	if err != nil {
		return Result{}, err
	}
	if review != nil {
		return Result{}, &FileError{ConfigPath, ErrConfig}
	}
	if !sameIDs(shown, list) {
		return Result{}, ErrChanged
	}
	if err := acceptable(list, k.own); err != nil {
		return Result{}, err
	}
	commit, res, err := s.apply(ctx, "set-up-encryption", actor, s.o.Msgs.Must("commit.secrets.setup", nil), keysOf(list), false)
	if err != nil {
		return res, err
	}
	if err := s.store(ctx, list, actor, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, kvConfirmed, ID(k.own))
		return err
	}); err != nil {
		return res, err
	}
	return res, s.record(ctx, audit.Info, audit.SecretsKeyConfirmed, actor, commit, map[string]string{"key_id": ID(k.own), "recipients": strconv.Itoa(len(list))})
}

// store replaces the accepted recipients; those that stay keep when and by whom they came.
func (s *Service) store(ctx context.Context, list []Recipient, actor string, more func(*sql.Tx) error) error {
	before, err := s.trusted(ctx)
	if err != nil {
		return err
	}
	now, have := store.Time(s.o.Now()), keysOf(list)
	err = s.o.DB.Write(ctx, func(tx *sql.Tx) error {
		for _, r := range before {
			if slices.Contains(have, r.Key) {
				continue
			}
			if _, err := tx.Exec(`DELETE FROM trusted_recipients WHERE recipient = ?`, r.Key); err != nil {
				return err
			}
		}
		for _, r := range list {
			if _, err := tx.Exec(`INSERT INTO trusted_recipients (recipient, name, added, added_by) VALUES (?, ?, ?, ?) ON CONFLICT (recipient) DO NOTHING`,
				r.Key, r.Name, now, actor); err != nil {
				return err
			}
		}
		if more != nil {
			return more(tx)
		}
		return nil
	})
	s.changed()
	return err
}

// apply writes the recipients into .sops.yaml and encrypts every file again that is not for
// exactly them, in one commit. With renew, after a recipient was removed, every file gets a new
// data key, also one whose lines name the right recipients already: those lines are not covered
// by the checksum, and the old data key, which the removed recipient can find in the history of
// Git, would open the file (D-154). Files that rosdock cannot encrypt again stay as they are;
// their paths come back, so that the person sees what others may still read.
func (s *Service) apply(ctx context.Context, action, actor, subject string, recipients []string, renew bool) (string, Result, error) {
	k := s.currentKey()
	var res Result
	commit, err := s.commit(ctx, action, actor, func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
		res = Result{Skipped: []string{}} // the commit may be built again after a fetch
		e := repo.Edit{Subject: subject, Write: map[string]repo.File{}}
		if err := settings(ctx, head, recipients, &e); err != nil {
			return e, err
		}
		files, problems, err := envFiles(ctx, head)
		if err != nil {
			return e, err
		}
		res.Skipped = append(res.Skipped, problems...)
		for p, b := range files {
			switch fileState(b, k, recipients) {
			case FileOutdated, FilePartly:
			case FileEncrypted:
				if !renew {
					continue
				}
			case FileUnreadable, FileForeign:
				res.Skipped = append(res.Skipped, p)
				continue
			default:
				continue // plain or without values: the page shows them
			}
			out, err := s.o.Sops.Rekey(ctx, b, k, recipients)
			var le *LineError
			if errors.Is(err, ErrNoKey) || errors.Is(err, ErrForeign) || errors.Is(err, ErrSops) || errors.As(err, &le) {
				s.o.Log.Warn("a file of the repository could not be encrypted again; it stays as it is", "path", p)
				res.Skipped = append(res.Skipped, p)
				continue
			}
			if err != nil {
				return e, &FileError{p, err}
			}
			e.Write[p] = repo.File{Data: out}
		}
		slices.Sort(res.Skipped)
		return e, nil
	})
	return commit, res, err
}

// settings brings .sops.yaml and .gitattributes up to date.
func settings(ctx context.Context, head *repo.Snapshot, recipients []string, e *repo.Edit) error {
	read := func(p string) ([]byte, error) {
		b, err := head.ReadFile(ctx, p)
		if errors.Is(err, repo.ErrNotFound) {
			return nil, nil
		}
		return b, err
	}
	old, err := read(ConfigPath)
	if err != nil {
		return &FileError{ConfigPath, ErrConfig}
	}
	in, err := ParseConfig(old)
	if err != nil {
		return &FileError{ConfigPath, err}
	}
	if !slices.Equal(in, recipients) || OutdatedConfig(old) {
		out, err := RenderConfig(old, recipients)
		if err != nil {
			return &FileError{ConfigPath, err}
		}
		e.Write[ConfigPath] = repo.File{Data: out}
	}
	attr, err := read(AttributesPath)
	if err != nil {
		return nil // a link or something else: only readable differences are lost
	}
	if out := RenderAttributes(attr); len(out) != len(attr) {
		e.Write[AttributesPath] = repo.File{Data: out}
	}
	return nil
}

// commit makes one commit; nothing to change is no error.
func (s *Service) commit(ctx context.Context, action, actor string, build func(context.Context, *repo.Snapshot) (repo.Edit, error)) (string, error) {
	c, err := s.o.Repo.Commit(ctx, repo.Change{Action: action, Author: actor, Trigger: actor, Build: build})
	if errors.Is(err, repo.ErrNoChange) {
		return "", nil
	}
	return c, err
}

// ready returns the key and the accepted recipients, if rosdock may encrypt now.
func (s *Service) ready(ctx context.Context) (*Key, []Recipient, error) {
	k := s.currentKey()
	switch st, err := s.state(ctx, k, 0); {
	case err != nil:
		return nil, nil, err
	case st == StateOff:
		return nil, nil, ErrOff
	case st != StateReady:
		return nil, nil, ErrNotReady
	}
	list, err := s.trusted(ctx)
	if err != nil {
		return nil, nil, err
	}
	if !slices.Contains(keysOf(list), k.own) {
		return nil, nil, ErrNotReady
	}
	return k, list, nil
}

// decided is ready, and no change of the recipients waits for a decision: an action must not
// overwrite one unseen.
func (s *Service) decided(ctx context.Context) ([]Recipient, error) {
	_, list, err := s.ready(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.differences(ctx, list)
	if err != nil {
		return nil, err
	}
	if r != nil {
		return nil, ErrUndecided
	}
	return list, nil
}

// checkName checks the name of a recipient and returns it without surrounding space.
// A private key pasted into the field of the name would land in a commit, the database and
// the audit log; the start of one is enough, because the field cuts it.
func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxNameRunes ||
		strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) ||
		strings.Contains(strings.ToUpper(name), "AGE-SECRET-KEY-") {
		return "", ErrName
	}
	return name, nil
}

// AddRecipient lets somebody else decrypt too, for example the emergency key, and encrypts
// every file again.
func (s *Service) AddRecipient(ctx context.Context, name, key, actor string) (Result, error) {
	ctx, cancel := detach(ctx)
	defer cancel()
	name, err := checkName(name)
	if err != nil {
		return Result{}, err
	}
	key = strings.TrimSpace(key)
	if err := CheckRecipient(key); err != nil {
		return Result{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.decided(ctx)
	if err != nil {
		return Result{}, err
	}
	if len(list) >= MaxRecipients {
		return Result{}, ErrTooMany
	}
	if slices.ContainsFunc(list, func(r Recipient) bool { return r.Key == key || strings.EqualFold(r.Name, name) }) {
		return Result{}, ErrDuplicate
	}
	list = append(list, Recipient{Key: key, Name: name})
	commit, res, err := s.apply(ctx, "add-secret-key", actor, s.o.Msgs.Must("commit.secrets.recipientAdded", map[string]string{"name": name}), keysOf(list), false)
	if err != nil {
		return res, err
	}
	if err := s.store(ctx, list, actor, nil); err != nil {
		return res, err
	}
	return res, s.record(ctx, audit.Warn, audit.SecretsRecipientAdded, actor, commit, map[string]string{"name": name, "key_id": ID(key)})
}

// RemoveRecipient takes the right away again. What somebody could read stays known to them, so
// the UI asks to change the values.
func (s *Service) RemoveRecipient(ctx context.Context, id, actor string) (Result, error) {
	ctx, cancel := detach(ctx)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.decided(ctx)
	if err != nil {
		return Result{}, err
	}
	i := slices.IndexFunc(list, func(r Recipient) bool { return r.ID == id })
	if i < 0 {
		return Result{}, ErrUnknown
	}
	gone := list[i]
	if gone.Own {
		return Result{}, ErrOwn
	}
	list = slices.Delete(list, i, i+1)
	name := gone.Name
	if name == "" {
		name = gone.ID
	}
	commit, res, err := s.apply(ctx, "remove-secret-key", actor, s.o.Msgs.Must("commit.secrets.recipientRemoved", map[string]string{"name": name}), keysOf(list), true)
	if err != nil {
		return res, err
	}
	if err := s.store(ctx, list, actor, nil); err != nil {
		return res, err
	}
	return res, s.record(ctx, audit.Warn, audit.SecretsRecipientRemoved, actor, commit,
		map[string]string{"name": name, "key_id": gone.ID, "skipped": strconv.Itoa(len(res.Skipped))})
}

// Decide accepts or rejects the recipients that came with a change of .sops.yaml. shown are the
// ids of the added and removed ones that the person saw.
func (s *Service) Decide(ctx context.Context, accept bool, shown []string, actor string) (Result, error) {
	ctx, cancel := detach(ctx)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	k, list, err := s.ready(ctx)
	if err != nil {
		return Result{}, err
	}
	r, err := s.differences(ctx, list)
	if err != nil {
		return Result{}, err
	}
	if r != nil && r.Problem != "" {
		return Result{}, &FileError{ConfigPath, ErrConfig}
	}
	if r == nil || !sameIDs(shown, slices.Concat(r.Added, r.Removed)) {
		return Result{}, ErrChanged
	}
	code, subject := audit.SecretsRecipientsRejected, "commit.secrets.rejected"
	if accept {
		code, subject = audit.SecretsRecipientsAccepted, "commit.secrets.accepted"
		removed := keysOf(r.Removed)
		list = append(slices.DeleteFunc(list, func(x Recipient) bool { return slices.Contains(removed, x.Key) }), r.Added...)
		if err := acceptable(list, k.own); err != nil {
			return Result{}, err
		}
	}
	renew := accept && len(r.Removed) > 0
	commit, res, err := s.apply(ctx, "decide-secret-keys", actor, s.o.Msgs.Must(subject, nil), keysOf(list), renew)
	if err != nil {
		return res, err
	}
	if accept {
		if err := s.store(ctx, list, actor, nil); err != nil {
			return res, err
		}
	}
	s.changed()
	return res, s.record(ctx, audit.Warn, code, actor, commit, map[string]string{"added": strconv.Itoa(len(r.Added)),
		"removed": strconv.Itoa(len(r.Removed)), "skipped": strconv.Itoa(len(res.Skipped))})
}

// EncryptFiles encrypts plain files of the repository, and brings encrypted ones up to date, in
// one commit. The plain values stay in the history of Git, which the UI says.
func (s *Service) EncryptFiles(ctx context.Context, paths []string, actor string) error {
	ctx, cancel := detach(ctx)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	k, list, err := s.ready(ctx)
	if err != nil {
		return err
	}
	recipients := keysOf(list)
	paths = sortedSet(paths)
	if len(paths) == 0 || len(paths) > maxRepoFiles {
		return ErrFile
	}
	commit, err := s.commit(ctx, "encrypt-files", actor, func(ctx context.Context, head *repo.Snapshot) (repo.Edit, error) {
		e := repo.Edit{Subject: s.o.Msgs.Must("commit.secrets.encrypted", nil),
			Body: s.o.Msgs.Must("commit.files", map[string]string{"files": joinPaths(paths)}), Write: map[string]repo.File{}}
		for _, p := range paths {
			if !MustEncrypt(p) {
				return e, &FileError{clip(p), ErrFile}
			}
			b, err := head.ReadFile(ctx, p)
			if err != nil {
				return e, &FileError{clip(p), ErrFile}
			}
			out, err := s.encryptOne(ctx, b, k, recipients)
			if err != nil {
				return e, &FileError{p, err}
			}
			if out != nil {
				e.Write[p] = repo.File{Data: out}
			}
		}
		return e, nil
	})
	if err != nil {
		return err
	}
	s.changed()
	if commit == "" {
		return nil
	}
	return s.record(ctx, audit.Info, audit.SecretsFilesEncrypted, actor, commit, map[string]string{"files": joinPaths(paths)})
}

// encryptOne returns the encrypted content of a file, nil if it is right already.
func (s *Service) encryptOne(ctx context.Context, b []byte, k *Key, recipients []string) ([]byte, error) {
	switch fileState(b, k, recipients) {
	case FilePlain:
		return s.o.Sops.Encrypt(ctx, b, k, recipients)
	case FilePartly, FileOutdated:
		return s.o.Sops.Rekey(ctx, b, k, recipients)
	case FileForeign:
		return nil, ErrForeign
	case FileUnreadable:
		return nil, ErrNoKey
	}
	return nil, nil
}

// What a takeover of a stack does with its environment files (D-161).
const (
	EnvEncrypt = "encrypt"   // encrypted with the confirmed key
	EnvNoKey   = "no-key"    // encryption is not set up yet: they are left out
	EnvPlain   = "plaintext" // ROSDOCK_SECRETS_REPO_MODE=plaintext: readable, with a warning
	EnvOff     = "off"       // ROSDOCK_SECRETS_REPO_MODE=off: they are left out
)

// EnvMode says what a takeover does with environment files now.
func (s *Service) EnvMode(ctx context.Context) string {
	switch s.o.Mode {
	case ModeEncrypted:
	case ModePlaintext:
		return EnvPlain
	default:
		return EnvOff
	}
	if _, _, err := s.ready(ctx); err != nil {
		return EnvNoKey
	}
	return EnvEncrypt
}

// EncryptNew encrypts the plain content of an environment file that a takeover brings into
// the repository (D-161), for the accepted recipients. It never writes the plain content.
func (s *Service) EncryptNew(ctx context.Context, plain []byte) ([]byte, error) {
	k, list, err := s.ready(ctx)
	if err != nil {
		return nil, err
	}
	return s.o.Sops.Encrypt(ctx, plain, k, keysOf(list))
}

// joinPaths names files in a commit or an entry of the audit log, the first ones only.
func joinPaths(paths []string) string {
	const most = 10
	if len(paths) > most {
		return strings.Join(paths[:most], ", ") + " … (" + strconv.Itoa(len(paths)) + ")"
	}
	return strings.Join(paths, ", ")
}

// OnRemote looks at a change from the Git remote (M-REPO-04, M-REPO-08). It only records: the
// encryption uses the accepted recipients whatever .sops.yaml says, and a file with readable
// values, also an encrypted one, is shown. It runs in the worker of the repository and must not
// commit.
func (s *Service) OnRemote(ctx context.Context, u repo.Update) error {
	if s.o.Mode != ModeEncrypted {
		return nil
	}
	changed := map[string]bool{}
	for _, d := range u.Changes {
		if d.Status != repo.Deleted {
			changed[d.Path] = true
		}
	}
	files, _, err := envFiles(ctx, u.To)
	if err != nil {
		return err
	}
	var plain []string
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if changed[p] && readable(files[p]) {
			plain = append(plain, p)
		}
	}
	if len(plain) > 0 {
		s.o.Log.Warn(".env files with readable values came from the Git remote; encrypt them in the UI and create new values, as the old ones stay in the history", "count", len(plain), "commit", u.To.Commit)
		if err := s.recordRemote(ctx, audit.SecretsFilePlain, u.To.Commit, map[string]string{"files": joinPaths(plain)}); err != nil {
			return err
		}
	}
	var stray []string
	for p := range changed {
		if StrayConfig(p) {
			stray = append(stray, clip(p))
		}
	}
	if len(stray) > 0 {
		slices.Sort(stray)
		s.o.Log.Warn("settings files of sops besides .sops.yaml came from the Git remote; rosdock does not check them, delete them", "count", len(stray), "commit", u.To.Commit)
		if err := s.recordRemote(ctx, audit.SecretsConfigStray, u.To.Commit, map[string]string{"files": joinPaths(stray)}); err != nil {
			return err
		}
	}
	if !changed[ConfigPath] {
		return nil
	}
	_, accepted, err := s.ready(ctx)
	if errors.Is(err, ErrNotReady) {
		return nil // whoever confirms the key sees the recipients
	}
	if err != nil {
		return err
	}
	have := keysOf(accepted)
	list, err := configRecipients(ctx, u.To)
	if err != nil && problem(err) == "" {
		return err
	}
	if err == nil && slices.Equal(list, have) {
		return nil
	}
	missing := func(from, in []string) (n int) {
		for _, r := range from {
			if !slices.Contains(in, r) {
				n++
			}
		}
		return n
	}
	s.o.Log.Warn("the keys in .sops.yaml were changed in the Git remote; the change takes effect only after it is accepted in the UI", "commit", u.To.Commit)
	return s.recordRemote(ctx, audit.SecretsRecipientsPending, u.To.Commit,
		map[string]string{"added": strconv.Itoa(missing(list, have)), "removed": strconv.Itoa(missing(have, list))})
}

func (s *Service) recordRemote(ctx context.Context, code, commit string, params map[string]string) error {
	return s.o.Audit.Record(ctx, audit.Entry{Level: audit.Warn, Code: code, Actor: audit.ActorBot, Result: audit.Rejected, Commit: commit, Params: params})
}

// Hint turns an error of New into what to do; the caller logs it.
func Hint(err error) string {
	if errors.Is(err, ErrKeyMissing) {
		return "the repository holds encrypted .env files, but the age key that reads them is missing; put the backup of the key back as " + KeyFile +
			" in the data directory (mode 0600) or set ROSDOCK_SECRETS_AGE_KEY_FILE. rosdock does not create a new key, because it could not read these files"
	}
	return "cannot use the age key; check " + KeyFile + " in the data directory, or ROSDOCK_SECRETS_AGE_KEY_FILE"
}
