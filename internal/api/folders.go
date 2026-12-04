package api

import (
	"context"
	"net/http"
	"net/url"
)

// Folder is one entry of a project's flat folder list. ParentID is nil at the project root.
type Folder struct {
	ID              string  `json:"id"`
	ParentID        *string `json:"parent_id"`
	Name            string  `json:"name"`
	FollowRedirects string  `json:"follow_redirects"` // cascading setting: inherit|global|on|off
	Auth            Auth    `json:"auth"`             // cascading auth setting (auth.go)
	// PreScript / PostScript run around every send inside this folder (outer
	// folders first; they accumulate, they do not inherit/override).
	PreScript  string      `json:"pre_script"`
	PostScript string      `json:"post_script"`
	Proxy      NodeProxy   `json:"proxy"`   // cascading proxy setting (proxies.go)
	Timeout    NodeTimeout `json:"timeout"` // cascading timeout setting (timeout.go)
	SortOrder  int32       `json:"sort_order"`
	CreatedAt  string      `json:"created_at"`
}

// FolderDetail is a single folder as returned by create/rename/move.
type FolderDetail struct {
	ID              string      `json:"id"`
	ProjectID       string      `json:"project_id"`
	ParentID        *string     `json:"parent_id"`
	Name            string      `json:"name"`
	FollowRedirects string      `json:"follow_redirects"`
	Auth            Auth        `json:"auth"`
	PreScript       string      `json:"pre_script"`
	PostScript      string      `json:"post_script"`
	Proxy           NodeProxy   `json:"proxy"`
	Timeout         NodeTimeout `json:"timeout"`
	SortOrder       int32       `json:"sort_order"`
	CreatedAt       string      `json:"created_at"`
}

// FolderSettingsPatch updates a folder's cascading settings; nil = unchanged.
type FolderSettingsPatch struct {
	FollowRedirects *string    `json:"follow_redirects,omitempty"`
	Auth            *AuthPatch `json:"auth,omitempty"`
	PreScript       *string    `json:"pre_script,omitempty"`
	PostScript      *string    `json:"post_script,omitempty"`
	Proxy           any        `json:"proxy,omitempty"`   // nodeProxyWire(...) when set
	Timeout         any        `json:"timeout,omitempty"` // nodeTimeoutWire(...) when set
}

// WithProxy sets the patch's proxy object (proxy_id only for mode "proxy").
func (p FolderSettingsPatch) WithProxy(np NodeProxy) FolderSettingsPatch {
	p.Proxy = nodeProxyWire(np)
	return p
}

func folderPath(id string) string { return "/api/v1/folders/" + url.PathEscape(id) }

// CreateFolder creates a folder at the project root (parentID nil) or inside a folder.
func (c *APIClient) CreateFolder(ctx context.Context, projectID, name string, parentID *string) (FolderDetail, error) {
	var out FolderDetail
	body := map[string]any{"name": name, "parent_id": parentID} // nil encodes as null = root
	err := c.do(ctx, http.MethodPost, projectPath(projectID)+"/folders", body, &out)
	return out, err
}

// ListFolders returns every folder of a project as a flat list.
func (c *APIClient) ListFolders(ctx context.Context, projectID string) ([]Folder, error) {
	out := []Folder{}
	err := c.do(ctx, http.MethodGet, projectPath(projectID)+"/folders", nil, &out)
	for i := range out {
		out[i].Auth = NormalizeAuth(out[i].Auth)
		out[i].Proxy = NormalizeNodeProxy(out[i].Proxy)
		out[i].Timeout = NormalizeNodeTimeout(out[i].Timeout)
	}
	return out, err
}

// RenameFolder renames a folder.
func (c *APIClient) RenameFolder(ctx context.Context, id, name string) (FolderDetail, error) {
	var out FolderDetail
	err := c.do(ctx, http.MethodPatch, folderPath(id), map[string]string{"name": name}, &out)
	return out, err
}

// SetFolderFollowRedirects sets a folder's cascading follow_redirects value.
func (c *APIClient) SetFolderFollowRedirects(ctx context.Context, id, value string) (FolderDetail, error) {
	var out FolderDetail
	err := c.do(ctx, http.MethodPatch, folderPath(id), map[string]string{"follow_redirects": value}, &out)
	return out, err
}

// UpdateFolderSettings patches a folder's cascading settings in one request.
func (c *APIClient) UpdateFolderSettings(ctx context.Context, id string, patch FolderSettingsPatch) (FolderDetail, error) {
	var out FolderDetail
	err := c.do(ctx, http.MethodPatch, folderPath(id), patch, &out)
	return out, err
}

// MoveFolder moves a folder under parentID (nil = project root), after its new
// siblings. The server rejects moving a folder into itself or a descendant.
func (c *APIClient) MoveFolder(ctx context.Context, id string, parentID *string) (FolderDetail, error) {
	var out FolderDetail
	err := c.do(ctx, http.MethodPost, folderPath(id)+"/move", map[string]any{"parent_id": parentID}, &out)
	return out, err
}

// ReorderFolders sets the order of the folders directly under parentID (nil =
// root). folderIDs must list exactly those siblings.
func (c *APIClient) ReorderFolders(ctx context.Context, projectID string, parentID *string, folderIDs []string) error {
	body := map[string]any{"project_id": projectID, "parent_id": parentID, "folder_ids": nonNil(folderIDs)}
	return c.do(ctx, http.MethodPut, "/api/v1/folders/order", body, nil)
}

// DeleteFolder deletes a folder and everything inside it.
func (c *APIClient) DeleteFolder(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, folderPath(id), nil, nil)
}
