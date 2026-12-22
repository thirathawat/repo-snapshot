// Package remote downloads commits from Git servers over HTTP.
//
// It uses version 2 of Git's protocol, which https://git-scm.com/docs/protocol-v2 describes.
package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/thirathawat/repo-snapshot/internal/object"
	"github.com/thirathawat/repo-snapshot/internal/packfile"
)

const advertisementPath = "/info/refs"

// ParseURL parses the address of a repository, which must use HTTPS or HTTP without a login. Its errors don't repeat
// the text, because it can have a password.
func ParseURL(text string) (*url.URL, error) {
	parsed, err := url.Parse(text)
	if err != nil {
		return nil, errors.New("invalid URL: want an address like https://example.com/repo")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, errors.New("the repository needs a URL that starts with https:// or http://")
	}
	if parsed.Hostname() == "" {
		return nil, errors.New("invalid URL: it has no server")
	}
	if parsed.User != nil {
		return nil, errors.New("the URL has a user name, but a login isn't supported")
	}
	return parsed, nil
}

// Fetch downloads the commit that ref names in the repository at repoURL. The ref is a branch, a tag, the full hash
// of a commit, HEAD, or a full name such as refs/heads/main. A name that is both a branch and a tag is an error.
// The URL must come from ParseURL, which rejects what Fetch doesn't support, such as a login.
//
// Fetch returns the commit's hash and the objects that the server sent for the commit and its files, without the
// history. It checks only that the commit is among them, so other objects can be missing.
func Fetch(ctx context.Context, repoURL *url.URL, ref string) (object.Hash, map[object.Hash]object.Object, error) {
	repo, err := connect(ctx, repoURL)
	if err != nil {
		return object.Hash{}, nil, fmt.Errorf("connect to the server: %w", err)
	}
	hash, err := repo.resolveRef(ctx, ref)
	if err != nil {
		return object.Hash{}, nil, fmt.Errorf("find the commit: %w", err)
	}
	objects, err := repo.fetchObjects(ctx, hash)
	if err != nil {
		return object.Hash{}, nil, fmt.Errorf("download %s: %w", hash, err)
	}
	commit, err := findCommit(objects, hash)
	if err != nil {
		return object.Hash{}, nil, fmt.Errorf("find the commit: %w", err)
	}
	return commit, objects, nil
}

// repository is a repository on a server that supports protocol version 2.
type repository struct {
	url string
}

// connect checks that the server has a repository that this package can read.
func connect(ctx context.Context, repoURL *url.URL) (*repository, error) {
	address := repoURL.JoinPath(advertisementPath)
	address.RawQuery = "service=git-upload-pack"
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := send(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if err := checkCapabilities(response.Body); err != nil {
		return nil, err
	}

	// The server can redirect the first request, and the others must go to the same address.
	finalURL := *response.Request.URL
	finalURL.RawQuery, finalURL.Fragment = "", ""
	return &repository{url: strings.TrimSuffix(finalURL.String(), advertisementPath)}, nil
}

// checkCapabilities returns an error if the capabilities that a server sends exclude what this package needs.
func checkCapabilities(body io.Reader) error {
	first, err := readPacket(body)
	if err != nil {
		return err
	}
	// Some servers send this header before the capabilities, with a flush packet after it.
	if strings.HasPrefix(first.text(), "# service=") {
		if _, err := readPacket(body); err != nil {
			return err
		}
		if first, err = readPacket(body); err != nil {
			return err
		}
	}
	if first.text() != "version 2" {
		return errors.New("the server doesn't support Git protocol version 2")
	}
	for {
		capability, err := readPacket(body)
		if err != nil {
			return err
		}
		if capability.kind == flushPacket {
			return nil
		}
		if format, found := strings.CutPrefix(capability.text(), "object-format="); found && format != "sha1" {
			return errors.New("SHA-256 repositories aren't supported")
		}
	}
}

// resolveRef returns the hash of the object that ref names, which can be a tag object.
func (r *repository) resolveRef(ctx context.Context, ref string) (object.Hash, error) {
	if hash, err := object.ParseHash(ref); err == nil {
		return hash, nil
	}
	if ref == "HEAD" || strings.HasPrefix(ref, "refs/") {
		refs, err := r.listRefs(ctx, ref)
		if err != nil {
			return object.Hash{}, err
		}
		hash, found := refs[ref]
		if !found {
			return object.Hash{}, fmt.Errorf("the repository has no ref %q", ref)
		}
		return hash, nil
	}

	branch, tag := "refs/heads/"+ref, "refs/tags/"+ref
	refs, err := r.listRefs(ctx, branch, tag)
	if err != nil {
		return object.Hash{}, err
	}
	branchHash, isBranch := refs[branch]
	tagHash, isTag := refs[tag]
	switch {
	case isBranch && isTag:
		return object.Hash{}, fmt.Errorf("%q is a branch and a tag: use %s or %s", ref, branch, tag)
	case isBranch:
		return branchHash, nil
	case isTag:
		return tagHash, nil
	default:
		return object.Hash{}, fmt.Errorf("the repository has no branch or tag %q (a commit needs its full hash)", ref)
	}
}

// listRefs returns the hashes of the refs whose names start with one of the prefixes. Servers can ignore the prefixes.
func (r *repository) listRefs(ctx context.Context, prefixes ...string) (map[string]object.Hash, error) {
	args := make([]string, len(prefixes))
	for i, prefix := range prefixes {
		args[i] = "ref-prefix " + prefix
	}
	body, err := r.run(ctx, "ls-refs", args...)
	if err != nil {
		return nil, err
	}
	defer body.Close()

	refs := map[string]object.Hash{}
	for {
		line, err := readPacket(body)
		if err != nil {
			return nil, err
		}
		if line.kind == flushPacket {
			return refs, nil
		}
		hashText, name, found := strings.Cut(line.text(), " ")
		if !found {
			return nil, fmt.Errorf("invalid ref %q", line.text())
		}
		hash, err := object.ParseHash(hashText)
		if err != nil {
			return nil, err
		}
		refs[name] = hash
	}
}

// fetchObjects downloads the object with the given hash and the objects it needs, without the parents of commits.
func (r *repository) fetchObjects(ctx context.Context, hash object.Hash) (map[object.Hash]object.Object, error) {
	body, err := r.run(ctx, "fetch", "want "+hash.String(), "deepen 1", "ofs-delta", "no-progress", "done")
	if err != nil {
		return nil, err
	}
	defer body.Close()

	// Other sections can come before the pack.
	for {
		line, err := readPacket(body)
		if err != nil {
			return nil, err
		}
		if line.kind == flushPacket {
			return nil, errors.New("the server sent no packfile")
		}
		if line.text() == "packfile" {
			break
		}
	}
	pack, err := readBands(body)
	if err != nil {
		return nil, err
	}
	return packfile.Read(pack)
}

// The bands that the server mixes in one response.
const (
	dataBand     = 1
	progressBand = 2
	errorBand    = 3
)

// readBands returns the content of the data band.
func readBands(body io.Reader) ([]byte, error) {
	var content bytes.Buffer
	for {
		next, err := readPacket(body)
		if err != nil {
			return nil, err
		}
		if next.kind == flushPacket {
			return content.Bytes(), nil
		}
		if len(next.data) == 0 {
			return nil, errors.New("a packet has no band")
		}
		switch band, data := next.data[0], next.data[1:]; band {
		case dataBand:
			content.Write(data)
		case progressBand:
		case errorBand:
			return nil, serverError(string(data))
		default:
			return nil, fmt.Errorf("invalid band %d", band)
		}
	}
}

// run sends a command and returns the body of the response.
func (r *repository) run(ctx context.Context, command string, args ...string) (io.ReadCloser, error) {
	body := strings.NewReader(encodeCommand(command, args...))
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url+"/git-upload-pack", body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/x-git-upload-pack-request")
	response, err := send(request)
	if err != nil {
		return nil, err
	}
	return response.Body, nil
}

// send sends a request for protocol version 2. The caller must close the body of the response.
func send(request *http.Request) (*http.Response, error) {
	request.Header.Set("Git-Protocol", "version=2")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	switch response.StatusCode {
	case http.StatusOK:
		return response, nil
	case http.StatusUnauthorized:
		err = errors.New("the repository doesn't exist or needs a login, which isn't supported")
	default:
		err = fmt.Errorf("the server responded with %q", response.Status)
	}
	return nil, errors.Join(err, response.Body.Close())
}

// findCommit returns the commit that the object with the given hash is or, if the object is a tag, leads to.
func findCommit(objects map[object.Hash]object.Object, hash object.Hash) (object.Hash, error) {
	for {
		found, ok := objects[hash]
		if !ok {
			return object.Hash{}, fmt.Errorf("the server didn't send object %s", hash)
		}
		switch found.Type {
		case object.Commit:
			return hash, nil
		case object.Tag:
			target, err := found.TagTarget()
			if err != nil {
				return object.Hash{}, fmt.Errorf("read tag %s: %w", hash, err)
			}
			hash = target
		default:
			return object.Hash{}, fmt.Errorf("%s is a %s, not a commit", hash, found.Type)
		}
	}
}
