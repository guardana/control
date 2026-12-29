package gatewayconfig

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/guardana/control/internal/files"
)

// AuthorizationFileKey names the file the collector's credential is read
// from, the value of the Authorization header the exporter sends.
const AuthorizationFileKey = "export.authorization_file"

// PDPProxyKey names the proxy the questions to the decision point go through,
// whose userinfo is a credential.
const PDPProxyKey = "pdp.proxy"

// ExportEndpointKey names the collector's URL and UpstreamsPrefix begins every
// key of an upstream, whose endpoint is a URL. Either URL may carry a
// credential in its userinfo or its query.
const (
	ExportEndpointKey = "export.endpoint"
	UpstreamsPrefix   = "upstreams."
)

// AuthorizationHeader is the header export.authorization_file sets, spelled
// as a header name of the configuration is.
const AuthorizationHeader = "Authorization"

// maxAuthorizationBytes bounds export.authorization_file, which holds one
// header value.
const maxAuthorizationBytes = 8 << 10

// The permission bits a credential file may not carry. A group bit is
// refused with the others': which accounts a group holds cannot be read from
// the files on every system, so no group can be shown to hold the plane's
// account alone.
const (
	othersAccess fs.FileMode = 0o007
	groupAccess  fs.FileMode = 0o070
)

// The refusals of the file and of what it holds. None quotes the value.
var (
	errAuthorizationLink  = errors.New("a symbolic link stands at the name; name the file itself")
	errAuthorizationEmpty = errors.New("holds no value; it holds the Authorization header's value on one line")
	errAuthorizationLine  = errors.New("holds more than one line, a control character or a character outside printable ASCII; " +
		"it holds the Authorization header's value on one line")
	errAuthorizationACL = errors.New("it carries an access control list, which may let another account read the credential " +
		"whatever its mode says; remove the list")
	errAuthorizationValue = errors.New("holds an Authorization header's value where the path of the file holding it belongs; " +
		"the value is not repeated here")
)

// authSchemes are the HTTP authentication schemes a value of
// export.authorization_file is refused for starting with: such a value is the
// credential itself, pasted where its file's path belongs.
var authSchemes = []string{"basic", "bearer", "digest", "hoba", "mutual", "negotiate", "oauth", "token", "apikey"}

// credentialPath marks the key naming the credential's file: a value that
// starts with an authentication scheme and a space is refused without being
// repeated, as filePath refuses key text.
func credentialPath[T any](f field[T]) field[T] {
	set := f.set
	f.set = func(t *T, v string) error {
		scheme, _, spaced := strings.Cut(strings.TrimLeft(v, " \t"), " ")
		if spaced && slices.Contains(authSchemes, strings.ToLower(scheme)) {
			return errAuthorizationValue
		}
		return set(t, v)
	}
	return f
}

// LoadPlane is Load for the plane that runs the configuration: it also reads
// export.authorization_file, which only the plane's account may read, so a
// reader of the configuration that is not the plane loads it with Load.
func LoadPlane(path string, environ []string) (*Config, error) {
	c, err := Load(path, environ)
	if err != nil {
		return nil, err
	}
	if err := c.readAuthorization(); err != nil {
		return nil, err
	}
	return c, nil
}

// readAuthorization sets the Authorization header from
// export.authorization_file, which is refused beside an Authorization header
// the file or the environment sets. A refusal names the file and why, never
// what it holds.
func (c *Config) readAuthorization() error {
	if c.Export.AuthorizationFile == "" {
		return nil
	}
	header := HeadersPrefix + AuthorizationHeader
	if _, set := c.Export.Headers[AuthorizationHeader]; set {
		return fmt.Errorf("%s: set, and %s sets %s too; the collector's credential comes from one of them",
			AuthorizationFileKey, c.source[header], header)
	}
	path := c.Resolve(c.Export.AuthorizationFile)
	if _, err := os.Lstat(path); err != nil {
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			err = pathErr.Err
		}
		return fmt.Errorf("%s: the path it names: %w; the path is not repeated here, since a credential set in its place would be",
			AuthorizationFileKey, err)
	}
	value, err := readAuthorizationFile(path)
	if err != nil {
		return fmt.Errorf("%s: %s: %w", AuthorizationFileKey, path, err)
	}
	c.Export.Headers[AuthorizationHeader] = value
	c.authorizationRead = true
	return nil
}

// readAuthorizationFile reads the one value the file at path holds, once the
// file and every entry on its path are judged as the configuration's are and
// the file is held to judgeAuthorization.
func readAuthorizationFile(path string) (string, error) {
	named, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if named.Mode()&fs.ModeSymlink != 0 {
		return "", errAuthorizationLink
	}
	raw, _, err := readJudgedAs(path, judgeAuthorization, maxAuthorizationBytes)
	switch {
	case errors.Is(err, files.ErrTooLarge):
		return "", fmt.Errorf("over %d bytes", maxAuthorizationBytes)
	case err != nil:
		return "", err
	}
	value := strings.TrimSuffix(string(raw), "\n")
	switch {
	case strings.Trim(value, " \t") == "":
		return "", errAuthorizationEmpty
	case strings.ContainsFunc(value, func(r rune) bool { return r != '\t' && (r < ' ' || r > '~') }):
		return "", errAuthorizationLine
	}
	return value, nil
}

// judgeAuthorization refuses a credential file that is not regular, that
// its group or others may reach at all, that has a second name, that an
// account other than the plane's or root owns, or that carries an access
// control list or one the platform cannot say whether it does. The list is
// asked of the path, so the entry there is held to be the file opened.
func judgeAuthorization(path string, info fs.FileInfo) error {
	mode := info.Mode()
	perm := mode.Perm()
	switch {
	case !mode.IsRegular():
		return fmt.Errorf("%w: %s", files.ErrNotRegular, mode.Type())
	case perm&othersAccess != 0:
		return fmt.Errorf("%w: mode %04o; every other account may reach the credential, so the file takes mode 0600 or 0400",
			files.ErrMode, perm)
	case perm&groupAccess != 0:
		return fmt.Errorf("%w: mode %04o; its group may reach the credential, and which accounts a group holds cannot be read here, "+
			"so the file takes mode 0600 or 0400", files.ErrMode, perm)
	case !singleName(info):
		return errSecondName
	}
	if err := checkConfigOwner(info); err != nil {
		return err
	}
	acl, err := hasACL(path, info)
	switch {
	case err != nil:
		return fmt.Errorf("whether it carries an access control list is not known: %w", err)
	case acl:
		return errAuthorizationACL
	}
	again, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(again, info) {
		return errChanged
	}
	return nil
}

// ExportHeaders is the headers the exporter sends. A configuration whose
// export.authorization_file was not read, as Load leaves it, is refused
// rather than exported without its credential.
func (c *Config) ExportHeaders() (map[string]string, error) {
	if c.Export.AuthorizationFile != "" && !c.authorizationRead {
		return nil, fmt.Errorf("%s: set, and the file was not read, so the export would carry no credential", AuthorizationFileKey)
	}
	return c.Export.Headers, nil
}

// othersRead is the permission bits that let an account other than the owner
// read a file.
const othersRead fs.FileMode = 0o044

// CredentialsOthersMayRead names, sorted, each key the configuration file sets
// that holds a credential while the file's mode lets its group or others read
// it, and returns that mode: every header under export.headers and pdp.headers,
// a pdp.proxy with userinfo, and an export.endpoint or an upstream's endpoint
// with userinfo, a query value or a query part with no "=". A key the file sets
// is named even when the environment sets it again, since the file still holds
// it, and a URL then whatever it carries, since the file's value is not kept.
// One only the environment or export.authorization_file sets is not named.
func (c *Config) CredentialsOthersMayRead() ([]string, fs.FileMode) {
	if c.read == nil || c.read.Mode().Perm()&othersRead == 0 {
		return nil, 0
	}
	return c.fileCredentials(), c.read.Mode().Perm()
}

// CredentialsAListMayOpen names the keys CredentialsOthersMayRead would, where
// the file's mode is closed to its group and others and the file carries an
// access control list, as FileCarriesAList finds it. An error says why whether
// it carries one is not known, and the keys are named then too; where
// FileCarriesAList answers false for want of an answer, none is.
func (c *Config) CredentialsAListMayOpen() ([]string, error) {
	if c.read == nil || c.read.Mode().Perm()&othersRead != 0 {
		return nil, nil
	}
	keys := c.fileCredentials()
	if len(keys) == 0 {
		return nil, nil
	}
	acl, err := c.FileCarriesAList()
	if err == nil && !acl {
		return nil, nil
	}
	return keys, err
}

// listAsked is whether the system this runs on is asked for the list of the
// configuration file.
var listAsked = asksForAList(runtime.GOOS)

// asksForAList is false on Linux alone, where the mode's group bits are the
// mask of a POSIX access control list, so what the mode closes to the group and
// others the list opens to no account it names.
func asksForAList(goos string) bool { return goos != "linux" }

// FileCarriesAList reports whether the file the configuration was read from
// carries an access control list that may let another account read or change it
// whatever its mode says. What the list grants is not read, so one that only
// denies counts. An error says why the answer is not known. False is not always
// a file without a list: Linux is not asked, and its mode answers for a POSIX
// list and for no other kind; the lists of a Unix that is neither Linux nor
// macOS are not read; and a macOS file system that keeps none answers so.
func (c *Config) FileCarriesAList() (bool, error) {
	if c.read == nil || !listAsked {
		return false, nil
	}
	// The list is asked of a path, so the links on it are followed first and
	// the entry there is held to be the file read.
	path, err := filepath.EvalSymlinks(c.path)
	if err != nil {
		return false, err
	}
	acl, err := hasACL(path, c.read)
	if err != nil {
		return false, err
	}
	again, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !os.SameFile(again, c.read) {
		return false, errChanged
	}
	return acl, nil
}

// fileCredentials names, sorted, each key the configuration file sets that
// holds a credential, or whose value in the file is not known to hold none.
func (c *Config) fileCredentials() []string {
	setAgain := EnvironmentOverrides(c)
	var keys []string
	for _, key := range c.fileKeys {
		carries, isURL := c.urlCarriesCredential(key)
		switch {
		case strings.HasPrefix(key, HeadersPrefix), strings.HasPrefix(key, PDPHeadersPrefix):
			keys = append(keys, key)
		case isURL && (carries || slices.Contains(setAgain, key)):
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return keys
}

// urlCarriesCredential reports whether the URL key holds may carry a
// credential, and whether key is one of the keys whose URL may.
func (c *Config) urlCarriesCredential(key string) (carries, isURL bool) {
	switch key {
	case PDPProxyKey:
		return len(userinfoSecrets(key, parseURL(c.PDP.Proxy))) > 0, true
	case ExportEndpointKey:
		return endpointCarriesCredential(key, c.Export.Endpoint), true
	}
	for i, up := range c.Upstreams {
		if key == upstreamEndpointKey(i) {
			return endpointCarriesCredential(key, up.Endpoint), true
		}
	}
	return false, false
}

// endpointCarriesCredential reports whether endpoint holds what Secrets lists
// of it, or a query part with no "=", which may be a token. Secrets leaves such
// a part out: it is as likely a flag's name, and an answer that repeats a
// listed value is withheld.
func endpointCarriesCredential(key, endpoint string) bool {
	if len(endpointSecrets(key, endpoint)) > 0 {
		return true
	}
	u := parseURL(endpoint)
	return u != nil && slices.ContainsFunc(strings.Split(u.RawQuery, "&"), func(part string) bool {
		return part != "" && !strings.Contains(part, "=")
	})
}

// upstreamEndpointKey is the key of the i-th upstream's endpoint.
func upstreamEndpointKey(i int) string { return UpstreamsPrefix + strconv.Itoa(i) + ".endpoint" }
