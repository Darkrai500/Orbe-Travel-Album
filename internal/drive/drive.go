// Package drive wraps the Google Drive API for listing and downloading image
// files in a folder tree, authenticated via OAuth 2.0 user credentials.
//
// Credentials and tokens are passed in-memory (they live per-user in the
// database, not on disk) so each user connects their own Drive. The web consent
// flow is: build an auth URL with AuthCodeURL, redirect the user to Google,
// then Exchange the returned code for a token. Tokens auto-refresh; callers can
// read the latest token with Client.Token to persist refreshes.
package drive

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	googledrive "google.golang.org/api/drive/v3"
	"google.golang.org/api/option"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// Scope is the OAuth scope requested: read-only access to Drive.
const Scope = googledrive.DriveReadonlyScope

// Client lists and downloads image files from a Drive folder tree.
type Client struct {
	svc       *googledrive.Service
	folderID  string
	folderIDs []string // root + all descendant folder IDs (cached at startup)
	ts        oauth2.TokenSource
}

// File is a minimal representation of a Drive file entry.
type File struct {
	ID   string
	Name string
}

// ConfigFromJSON parses an OAuth client_secret JSON (downloaded from Google
// Cloud Console) into an oauth2.Config with the Drive read-only scope.
// redirectURL is the callback the user returns to after consent; pass "" when
// the config is only used to refresh an existing token (refresh doesn't need
// a redirect).
func ConfigFromJSON(credentialsJSON []byte, redirectURL string) (*oauth2.Config, error) {
	cfg, err := google.ConfigFromJSON(credentialsJSON, Scope)
	if err != nil {
		return nil, fmt.Errorf("drive: parse credentials: %w", err)
	}
	if redirectURL != "" {
		cfg.RedirectURL = redirectURL
	}
	return cfg, nil
}

// ParseToken decodes a stored oauth2 token JSON.
func ParseToken(tokenJSON []byte) (*oauth2.Token, error) {
	tok := &oauth2.Token{}
	if err := json.Unmarshal(tokenJSON, tok); err != nil {
		return nil, fmt.Errorf("drive: parse token: %w", err)
	}
	return tok, nil
}

// MarshalToken encodes a token for storage.
func MarshalToken(tok *oauth2.Token) (string, error) {
	b, err := json.Marshal(tok)
	if err != nil {
		return "", fmt.Errorf("drive: marshal token: %w", err)
	}
	return string(b), nil
}

// ReadTokenFile reads a legacy on-disk token file (as produced by the old
// --drive-setup flow). Used by the SQLite import to migrate the primary user's
// existing Drive connection into the database.
func ReadTokenFile(path string) (*oauth2.Token, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("drive: read token %s: %w", path, err)
	}
	return ParseToken(b)
}

// AuthCodeURL builds the Google consent URL for the web flow. state should be
// an unguessable, verifiable value tying the callback to the requesting user.
// AccessTypeOffline + ApprovalForce ensure a refresh token is issued.
func AuthCodeURL(cfg *oauth2.Config, state string) string {
	return cfg.AuthCodeURL(state, oauth2.AccessTypeOffline, oauth2.ApprovalForce)
}

// Exchange swaps an authorization code for a token.
func Exchange(ctx context.Context, cfg *oauth2.Config, code string) (*oauth2.Token, error) {
	tok, err := cfg.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("drive: exchange code: %w", err)
	}
	return tok, nil
}

// NewClient builds a Drive client from a config and token. The token source
// auto-refreshes; use Token to read the latest (possibly refreshed) token so
// callers can persist it.
func NewClient(ctx context.Context, cfg *oauth2.Config, tok *oauth2.Token, folderID string) (*Client, error) {
	ts := cfg.TokenSource(ctx, tok)
	httpClient := oauth2.NewClient(ctx, ts)
	svc, err := googledrive.NewService(ctx, option.WithHTTPClient(httpClient))
	if err != nil {
		return nil, fmt.Errorf("drive: new service: %w", err)
	}
	c := &Client{svc: svc, folderID: folderID, ts: ts}
	ids, err := c.allFolderIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("drive: list subfolders: %w", err)
	}
	c.folderIDs = ids
	return c, nil
}

// Token returns the current OAuth token, refreshing it if it has expired. Use
// it after a sync to detect and persist refreshed tokens.
func (c *Client) Token() (*oauth2.Token, error) {
	return c.ts.Token()
}

// ListNewFiles returns the image files to process and the next page token.
//
// Pass "" as pageToken on the first call: it lists all current images in the
// folder tree and returns an initial change-tracking token. On subsequent calls,
// pass the stored token to receive only new or modified files.
func (c *Client) ListNewFiles(ctx context.Context, pageToken string) (files []File, nextPageToken string, err error) {
	if pageToken == "" {
		return c.listInitial(ctx)
	}
	return c.listChanges(ctx, pageToken)
}

func (c *Client) listInitial(ctx context.Context) ([]File, string, error) {
	startResp, err := c.svc.Changes.GetStartPageToken().Context(ctx).Do()
	if err != nil {
		return nil, "", fmt.Errorf("drive: get start token: %w", err)
	}

	// Query images across all folder IDs (root + subfolders).
	parentClauses := make([]string, len(c.folderIDs))
	for i, id := range c.folderIDs {
		parentClauses[i] = fmt.Sprintf("'%s' in parents", id)
	}
	q := fmt.Sprintf("(%s) and mimeType contains 'image/' and trashed = false",
		strings.Join(parentClauses, " or "))

	var files []File
	nextPage := ""
	for {
		call := c.svc.Files.List().
			Context(ctx).
			Q(q).
			Fields("nextPageToken, files(id, name)")
		if nextPage != "" {
			call = call.PageToken(nextPage)
		}
		resp, err := call.Do()
		if err != nil {
			return nil, "", fmt.Errorf("drive: list files: %w", err)
		}
		for _, f := range resp.Files {
			files = append(files, File{ID: f.Id, Name: f.Name})
		}
		if resp.NextPageToken == "" {
			break
		}
		nextPage = resp.NextPageToken
	}
	return files, startResp.StartPageToken, nil
}

func (c *Client) listChanges(ctx context.Context, pageToken string) ([]File, string, error) {
	folderSet := make(map[string]struct{}, len(c.folderIDs))
	for _, id := range c.folderIDs {
		folderSet[id] = struct{}{}
	}

	var files []File
	token := pageToken
	for {
		resp, err := c.svc.Changes.List(token).
			Context(ctx).
			Fields("nextPageToken, newStartPageToken, changes(file(id, name, mimeType, parents, trashed))").
			Do()
		if err != nil {
			return nil, "", fmt.Errorf("drive: list changes: %w", err)
		}
		for _, ch := range resp.Changes {
			if ch.File == nil || ch.File.Trashed {
				continue
			}
			if !anyInSet(ch.File.Parents, folderSet) {
				continue
			}
			if !strings.HasPrefix(ch.File.MimeType, "image/") {
				continue
			}
			files = append(files, File{ID: ch.File.Id, Name: ch.File.Name})
		}
		if resp.NewStartPageToken != "" {
			return files, resp.NewStartPageToken, nil
		}
		token = resp.NextPageToken
	}
}

// Download saves the Drive file with the given ID to destPath.
func (c *Client) Download(ctx context.Context, fileID, destPath string) error {
	resp, err := c.svc.Files.Get(fileID).Context(ctx).Download()
	if err != nil {
		return fmt.Errorf("drive: get %s: %w", fileID, err)
	}
	defer resp.Body.Close()
	out, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("drive: create dest: %w", err)
	}
	defer out.Close()
	if _, err := io.Copy(out, resp.Body); err != nil {
		return fmt.Errorf("drive: write download: %w", err)
	}
	return nil
}

// allFolderIDs returns the root folder ID plus all descendant folder IDs via BFS.
func (c *Client) allFolderIDs(ctx context.Context) ([]string, error) {
	ids := []string{c.folderID}
	queue := []string{c.folderID}
	for len(queue) > 0 {
		parentID := queue[0]
		queue = queue[1:]
		resp, err := c.svc.Files.List().
			Context(ctx).
			Q(fmt.Sprintf("'%s' in parents and mimeType = 'application/vnd.google-apps.folder' and trashed = false", parentID)).
			Fields("files(id)").
			Do()
		if err != nil {
			return nil, fmt.Errorf("list subfolders of %s: %w", parentID, err)
		}
		for _, f := range resp.Files {
			ids = append(ids, f.Id)
			queue = append(queue, f.Id)
		}
	}
	return ids, nil
}

func anyInSet(parents []string, set map[string]struct{}) bool {
	for _, p := range parents {
		if _, ok := set[p]; ok {
			return true
		}
	}
	return false
}
