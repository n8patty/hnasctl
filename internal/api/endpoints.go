package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/n8patty/hnasctl/internal/pool"
)

// apiVersionNum parses the integer version from apiVersion (e.g. "v9" -> 9). Defaults to 9.
func (c *Client) apiVersionNum() int {
	s := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(c.apiVersion)), "v")
	if n, err := strconv.Atoi(s); err == nil && n > 0 {
		return n
	}
	return 9
}

// doWithFallback tries primaryPath first; if the HNAS firmware returns 404 Not Found,
// it transparently retries fallbackPath (supporting HNAS v7/v8/v9 path variations).
func (c *Client) doWithFallback(ctx context.Context, method, primaryPath, fallbackPath string, query url.Values, body any) (*Response, error) {
	resp, err := c.Do(ctx, method, primaryPath, query, body)
	if err != nil && fallbackPath != "" && IsNotFound(err) {
		return c.Do(ctx, method, fallbackPath, query, body)
	}
	return resp, err
}

// --- File Devices / System & Network Info ---

func (c *Client) GetFileDevices(ctx context.Context) (FileDevice, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/file-devices", nil, nil)
	if err != nil {
		return FileDevice{}, nil, err
	}
	item, err := DecodeObject[FileDevice](resp.Body, "fileDevice")
	return item, resp, err
}

func (c *Client) ListEthernetInterfaces(ctx context.Context) ([]EthernetInterface, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/file-devices/ethernet-interfaces", nil, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[EthernetInterface](resp.Body, "ethernetInterfaces")
	return items, resp, err
}

func (c *Client) ListNTPServers(ctx context.Context) ([]NTPServer, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/file-devices/ntp-servers", nil, nil)
	if err != nil {
		return nil, nil, err
	}
	// HNAS may return {"ntpServers": ["10.0.0.1", ...]} or objects; support both cleanly.
	var strList []string
	if strs, err := DecodeList[string](resp.Body, "ntpServers", "servers"); err == nil && len(strs) > 0 {
		strList = strs
		out := make([]NTPServer, 0, len(strList))
		for _, addr := range strList {
			out = append(out, NTPServer{Address: addr})
		}
		return out, resp, nil
	}
	items, err := DecodeList[NTPServer](resp.Body, "ntpServers", "servers")
	return items, resp, err
}

// --- Nodes ---

func (c *Client) ListNodes(ctx context.Context) ([]Node, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/nodes", nil, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[Node](resp.Body, "nodes", "clusterNodes")
	return items, resp, err
}

func (c *Client) GetNode(ctx context.Context, id string) (Node, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/nodes/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return Node{}, nil, err
	}
	item, err := DecodeObject[Node](resp.Body, "node")
	return item, resp, err
}

// --- Virtual Servers (EVS) ---

func (c *Client) ListVirtualServers(ctx context.Context) ([]VirtualServer, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/virtual-servers", nil, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[VirtualServer](resp.Body, "virtualServers", "evs", "virtual-servers")
	return items, resp, err
}

func (c *Client) GetVirtualServer(ctx context.Context, id string) (VirtualServer, *Response, error) {
	// Try direct path first, fall back to query lookup (?virtualServerId=...) used by HNAS v7/v8/v9.
	resp, err := c.Do(ctx, http.MethodGet, "/storage/virtual-servers/"+url.PathEscape(id), nil, nil)
	if err == nil {
		item, derr := DecodeObject[VirtualServer](resp.Body, "virtualServer", "evs")
		return item, resp, derr
	}
	if !IsNotFound(err) {
		return VirtualServer{}, nil, err
	}

	q := url.Values{}
	q.Set("virtualServerId", id)
	resp, err = c.Do(ctx, http.MethodGet, "/storage/virtual-servers", q, nil)
	if err != nil {
		return VirtualServer{}, nil, err
	}
	items, err := DecodeList[VirtualServer](resp.Body, "virtualServers")
	if err != nil {
		return VirtualServer{}, nil, err
	}
	if len(items) == 0 {
		return VirtualServer{}, nil, &APIError{
			StatusCode: http.StatusNotFound,
			Method:     http.MethodGet,
			URL:        "/storage/virtual-servers?virtualServerId=" + id,
			Message:    fmt.Sprintf("virtual server %q not found", id),
		}
	}
	return items[0], resp, nil
}

func (c *Client) CreateVirtualServer(ctx context.Context, payload map[string]any, wait bool) (*Response, error) {
	// Normalize version-specific parameter names (v7 vs v8/v9).
	body := make(map[string]any, len(payload))
	for k, v := range payload {
		body[k] = v
	}
	if c.apiVersionNum() <= 7 {
		if v, ok := body["nodeId"]; ok {
			delete(body, "nodeId")
			body["clusterNodeId"] = v
		}
		if v, ok := body["port"]; ok {
			delete(body, "port")
			body["ethernetLinkAggregation"] = v
		}
	}
	resp, err := c.Do(ctx, http.MethodPost, "/storage/virtual-servers", nil, body)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) UpdateVirtualServer(ctx context.Context, id string, payload map[string]any, wait bool) (*Response, error) {
	esc := url.PathEscape(id)
	resp, err := c.Do(ctx, http.MethodPatch, "/storage/virtual-servers/"+esc, nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) DeleteVirtualServer(ctx context.Context, id string, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodDelete, "/storage/virtual-servers/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) SetVirtualServerState(ctx context.Context, id string, enable bool, wait bool) (*Response, error) {
	esc := url.PathEscape(id)
	action := "disable"
	if enable {
		action = "enable"
	}
	resp, err := c.Do(ctx, http.MethodPost, "/storage/virtual-servers/"+esc+"/"+action, nil, nil)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

// --- Storage Pools (Spans) ---

func (c *Client) ListStoragePools(ctx context.Context) ([]StoragePool, *Response, error) {
	resp, err := c.doWithFallback(ctx, http.MethodGet, "/storage/storage-pools", "/storage/spans", nil, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[StoragePool](resp.Body, "storagePools", "spans", "storage-pools")
	return items, resp, err
}

func (c *Client) GetStoragePool(ctx context.Context, id string) (StoragePool, *Response, error) {
	esc := url.PathEscape(id)
	resp, err := c.Do(ctx, http.MethodGet, "/storage/storage-pools/"+esc, nil, nil)
	if err == nil {
		item, derr := DecodeObject[StoragePool](resp.Body, "storagePool", "span")
		return item, resp, derr
	}
	if !IsNotFound(err) {
		return StoragePool{}, nil, err
	}
	q := url.Values{}
	q.Set("storagePoolId", id)
	resp, err = c.Do(ctx, http.MethodGet, "/storage/storage-pools", q, nil)
	if err != nil {
		return StoragePool{}, nil, err
	}
	items, err := DecodeList[StoragePool](resp.Body, "storagePools")
	if err != nil {
		return StoragePool{}, nil, err
	}
	if len(items) == 0 {
		return StoragePool{}, nil, &APIError{
			StatusCode: http.StatusNotFound,
			Method:     http.MethodGet,
			URL:        "/storage/storage-pools?storagePoolId=" + id,
			Message:    fmt.Sprintf("storage pool %q not found", id),
		}
	}
	return items[0], resp, nil
}

// --- Filesystems ---

func (c *Client) ListFilesystems(ctx context.Context, virtualServerID, label string) ([]Filesystem, *Response, error) {
	q := url.Values{}
	if virtualServerID != "" {
		q.Set("virtualServerId", virtualServerID)
	}
	if label != "" {
		q.Set("label", label)
	}
	resp, err := c.Do(ctx, http.MethodGet, "/storage/filesystems", q, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[Filesystem](resp.Body, "filesystems", "fileSystems")
	return items, resp, err
}

func (c *Client) GetFilesystem(ctx context.Context, id string) (Filesystem, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/filesystems/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return Filesystem{}, nil, err
	}
	item, err := DecodeObject[Filesystem](resp.Body, "filesystem", "fileSystem")
	return item, resp, err
}

func (c *Client) CreateFilesystem(ctx context.Context, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodPost, "/storage/filesystems", nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) FormatFilesystem(ctx context.Context, id string, blockSize int64, wait bool) (*Response, error) {
	esc := url.PathEscape(id)
	resp, err := c.Do(ctx, http.MethodPost, "/storage/filesystems/"+esc+"/format", nil, map[string]any{"blockSize": blockSize})
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) ExpandFilesystem(ctx context.Context, id string, capacityBytes int64, wait bool) (*Response, error) {
	esc := url.PathEscape(id)
	resp, err := c.Do(ctx, http.MethodPost, "/storage/filesystems/"+esc+"/expand", nil, map[string]any{"capacity": capacityBytes})
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) MountFilesystem(ctx context.Context, id string, readOnly bool, wait bool) (*Response, error) {
	esc := url.PathEscape(id)
	var body any
	if readOnly {
		body = map[string]any{"readOnly": true}
	}
	resp, err := c.Do(ctx, http.MethodPost, "/storage/filesystems/"+esc+"/mount", nil, body)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) UnmountFilesystem(ctx context.Context, id string, force bool, wait bool) (*Response, error) {
	esc := url.PathEscape(id)
	var body any
	if force {
		body = map[string]any{"force": true}
	}
	resp, err := c.Do(ctx, http.MethodPost, "/storage/filesystems/"+esc+"/unmount", nil, body)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) DeleteFilesystem(ctx context.Context, id string, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodDelete, "/storage/filesystems/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

// --- CIFS / SMB Shares ---
// HNAS REST API v7/v8/v9 endpoints:
//   LIST:   GET    /v{N}/storage/virtual-servers/{virtualServerId}/cifs[?name=...]
//   GET:    GET    /v{N}/storage/filesystem-shares/cifs/{objectId}
//   CREATE: POST   /v{N}/storage/filesystem-shares/cifs
//   UPDATE: PATCH  /v{N}/storage/filesystem-shares/cifs/{objectId}
//   DELETE: DELETE /v{N}/storage/filesystem-shares/cifs/{objectId}
//   AUTH:   GET    /v{N}/storage/filesystem-shares/cifs/{objectId}/authentications

func (c *Client) listSharesForEVS(ctx context.Context, evsID, name string) ([]CIFSShare, *Response, error) {
	q := url.Values{}
	if name != "" {
		q.Set("name", name)
	}
	resp, err := c.Do(ctx, http.MethodGet, "/storage/virtual-servers/"+url.PathEscape(evsID)+"/cifs", q, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[CIFSShare](resp.Body, "filesystemShares", "cifsShares", "shares")
	for i := range items {
		if items[i].CanonicalEVS() == "" {
			items[i].VirtualServerID = FlexID(evsID)
		}
	}
	return items, resp, err
}

// ListCIFSShares lists SMB/CIFS shares. When evsID is specified it queries
// GET /storage/virtual-servers/{evsId}/cifs directly; when omitted it discovers
// all EVSs and fans out concurrently across them.
func (c *Client) ListCIFSShares(ctx context.Context, evsID, fsID, name string, concurrency int) ([]CIFSShare, *Response, error) {
	if evsID != "" {
		items, resp, err := c.listSharesForEVS(ctx, evsID, name)
		if err != nil {
			return nil, nil, err
		}
		if fsID != "" {
			items = filterCIFSSharesByFS(items, fsID)
			resp = nil // filtered view; marshal struct slice for -o json
		}
		return items, resp, nil
	}

	evses, _, err := c.ListVirtualServers(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("list virtual servers for CIFS shares: %w", err)
	}
	evsIDs := make([]string, 0, len(evses))
	for _, e := range evses {
		if id := e.CanonicalID(); id != "" {
			evsIDs = append(evsIDs, id)
		}
	}
	if len(evsIDs) == 0 {
		return nil, &Response{Body: []byte(`{"filesystemShares":[]}`)}, nil
	}

	results := pool.Map(ctx, evsIDs, concurrency, func(cCtx context.Context, id string) ([]CIFSShare, error) {
		shares, _, err := c.listSharesForEVS(cCtx, id, name)
		return shares, err
	})

	all := make([]CIFSShare, 0)
	var firstErr error
	anyOK := false
	for _, r := range results {
		if r.Err != nil {
			if IsUnauthorized(r.Err) {
				return nil, nil, r.Err
			}
			if firstErr == nil {
				firstErr = r.Err
			}
			continue
		}
		anyOK = true
		all = append(all, r.Value...)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !anyOK && firstErr != nil {
		return nil, nil, firstErr
	}
	if fsID != "" {
		all = filterCIFSSharesByFS(all, fsID)
	}
	raw, _ := json.Marshal(map[string]any{"filesystemShares": all})
	return all, &Response{StatusCode: http.StatusOK, Body: raw}, nil
}

func filterCIFSSharesByFS(items []CIFSShare, fsID string) []CIFSShare {
	out := make([]CIFSShare, 0, len(items))
	for _, s := range items {
		if strings.EqualFold(s.FilesystemID.String(), fsID) || strings.EqualFold(s.FilesystemLabel, fsID) {
			out = append(out, s)
		}
	}
	return out
}

func (c *Client) GetCIFSShare(ctx context.Context, objectID string) (CIFSShare, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/filesystem-shares/cifs/"+url.PathEscape(objectID), nil, nil)
	if err != nil {
		return CIFSShare{}, nil, err
	}
	item, err := DecodeObject[CIFSShare](resp.Body, "filesystemShare", "cifsShare", "share")
	return item, resp, err
}

func (c *Client) ListCIFSAuthentications(ctx context.Context, shareObjectID string) ([]CIFSAuthentication, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/filesystem-shares/cifs/"+url.PathEscape(shareObjectID)+"/authentications", nil, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[CIFSAuthentication](resp.Body, "cifsAuthentications")
	return items, resp, err
}

func (c *Client) CreateCIFSShare(ctx context.Context, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodPost, "/storage/filesystem-shares/cifs", nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) UpdateCIFSShare(ctx context.Context, objectID string, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodPatch, "/storage/filesystem-shares/cifs/"+url.PathEscape(objectID), nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) DeleteCIFSShare(ctx context.Context, objectID string, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodDelete, "/storage/filesystem-shares/cifs/"+url.PathEscape(objectID), nil, nil)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

// --- NFS Exports ---
// HNAS REST API v7/v8/v9 endpoints:
//   LIST:   GET    /v{N}/storage/virtual-servers/{virtualServerId}/nfs[?name=...]
//   GET:    GET    /v{N}/storage/filesystem-shares/nfs/{objectId}
//   CREATE: POST   /v{N}/storage/filesystem-shares/nfs
//   UPDATE: PATCH  /v{N}/storage/filesystem-shares/nfs/{objectId}
//   DELETE: DELETE /v{N}/storage/filesystem-shares/nfs/{objectId}

func (c *Client) listExportsForEVS(ctx context.Context, evsID, name string) ([]NFSExport, *Response, error) {
	q := url.Values{}
	if name != "" {
		if !strings.HasPrefix(name, "/") {
			name = "/" + name
		}
		q.Set("name", name)
	}
	resp, err := c.Do(ctx, http.MethodGet, "/storage/virtual-servers/"+url.PathEscape(evsID)+"/nfs", q, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[NFSExport](resp.Body, "filesystemShares", "nfsExports", "exports")
	for i := range items {
		if items[i].CanonicalEVS() == "" {
			items[i].VirtualServerID = FlexID(evsID)
		}
	}
	return items, resp, err
}

// ListNFSExports lists NFS exports. When evsID is specified it queries
// GET /storage/virtual-servers/{evsId}/nfs directly; when omitted it discovers
// all EVSs and fans out concurrently across them.
func (c *Client) ListNFSExports(ctx context.Context, evsID, fsID, name string, concurrency int) ([]NFSExport, *Response, error) {
	if evsID != "" {
		items, resp, err := c.listExportsForEVS(ctx, evsID, name)
		if err != nil {
			return nil, nil, err
		}
		if fsID != "" {
			items = filterNFSExportsByFS(items, fsID)
			resp = nil
		}
		return items, resp, nil
	}

	evses, _, err := c.ListVirtualServers(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("list virtual servers for NFS exports: %w", err)
	}
	evsIDs := make([]string, 0, len(evses))
	for _, e := range evses {
		if id := e.CanonicalID(); id != "" {
			evsIDs = append(evsIDs, id)
		}
	}
	if len(evsIDs) == 0 {
		return nil, &Response{Body: []byte(`{"filesystemShares":[]}`)}, nil
	}

	results := pool.Map(ctx, evsIDs, concurrency, func(cCtx context.Context, id string) ([]NFSExport, error) {
		exports, _, err := c.listExportsForEVS(cCtx, id, name)
		return exports, err
	})

	all := make([]NFSExport, 0)
	var firstErr error
	anyOK := false
	for _, r := range results {
		if r.Err != nil {
			if IsUnauthorized(r.Err) {
				return nil, nil, r.Err
			}
			if firstErr == nil {
				firstErr = r.Err
			}
			continue
		}
		anyOK = true
		all = append(all, r.Value...)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !anyOK && firstErr != nil {
		return nil, nil, firstErr
	}
	if fsID != "" {
		all = filterNFSExportsByFS(all, fsID)
	}
	raw, _ := json.Marshal(map[string]any{"filesystemShares": all})
	return all, &Response{StatusCode: http.StatusOK, Body: raw}, nil
}

func filterNFSExportsByFS(items []NFSExport, fsID string) []NFSExport {
	out := make([]NFSExport, 0, len(items))
	for _, e := range items {
		if strings.EqualFold(e.FilesystemID.String(), fsID) || strings.EqualFold(e.FilesystemLabel, fsID) {
			out = append(out, e)
		}
	}
	return out
}

func (c *Client) GetNFSExport(ctx context.Context, objectID string) (NFSExport, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/filesystem-shares/nfs/"+url.PathEscape(objectID), nil, nil)
	if err != nil {
		return NFSExport{}, nil, err
	}
	item, err := DecodeObject[NFSExport](resp.Body, "filesystemShare", "nfsExport", "export")
	return item, resp, err
}

func (c *Client) CreateNFSExport(ctx context.Context, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodPost, "/storage/filesystem-shares/nfs", nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) UpdateNFSExport(ctx context.Context, objectID string, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodPatch, "/storage/filesystem-shares/nfs/"+url.PathEscape(objectID), nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) DeleteNFSExport(ctx context.Context, objectID string, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodDelete, "/storage/filesystem-shares/nfs/"+url.PathEscape(objectID), nil, nil)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

// --- Snapshots ---
// HNAS REST API v7/v8/v9 endpoints:
//   LIST:   GET    /v{N}/storage/filesystem-snapshots/{filesystemId}/{appSearchId}  (default appSearchId="null")
//   GET:    GET    /v{N}/storage/filesystem-snapshots/{snapshotObjectId}
//   CREATE: POST   /v{N}/storage/filesystem-snapshots
//   DELETE: DELETE /v{N}/storage/filesystem-snapshots/{snapshotObjectId}

func (c *Client) listSnapshotsForFS(ctx context.Context, fsID, appSearchID string) ([]Snapshot, *Response, error) {
	if appSearchID == "" {
		appSearchID = "null"
	}
	path := "/storage/filesystem-snapshots/" + url.PathEscape(fsID) + "/" + url.PathEscape(appSearchID)
	resp, err := c.Do(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[Snapshot](resp.Body, "snapshots", "filesystemSnapshots")
	for i := range items {
		if items[i].FilesystemID == "" {
			items[i].FilesystemID = FlexID(fsID)
		}
	}
	return items, resp, err
}

func (c *Client) ListSnapshots(ctx context.Context, fsID, appSearchID string, concurrency int) ([]Snapshot, *Response, error) {
	if fsID != "" {
		return c.listSnapshotsForFS(ctx, fsID, appSearchID)
	}

	fses, _, err := c.ListFilesystems(ctx, "", "")
	if err != nil {
		return nil, nil, fmt.Errorf("list filesystems for snapshots: %w", err)
	}
	fsIDs := make([]string, 0, len(fses))
	for _, f := range fses {
		if id := f.CanonicalID(); id != "" {
			fsIDs = append(fsIDs, id)
		}
	}
	if len(fsIDs) == 0 {
		return nil, &Response{Body: []byte(`{"snapshots":[]}`)}, nil
	}

	results := pool.Map(ctx, fsIDs, concurrency, func(cCtx context.Context, id string) ([]Snapshot, error) {
		snaps, _, err := c.listSnapshotsForFS(cCtx, id, appSearchID)
		return snaps, err
	})

	all := make([]Snapshot, 0)
	var firstErr error
	anyOK := false
	for _, r := range results {
		if r.Err != nil {
			if IsUnauthorized(r.Err) {
				return nil, nil, r.Err
			}
			if firstErr == nil {
				firstErr = r.Err
			}
			continue
		}
		anyOK = true
		all = append(all, r.Value...)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !anyOK && firstErr != nil {
		return nil, nil, firstErr
	}
	raw, _ := json.Marshal(map[string]any{"snapshots": all})
	return all, &Response{StatusCode: http.StatusOK, Body: raw}, nil
}

func (c *Client) GetSnapshot(ctx context.Context, objectID string) (Snapshot, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/filesystem-snapshots/"+url.PathEscape(objectID), nil, nil)
	if err != nil {
		return Snapshot{}, nil, err
	}
	item, err := DecodeObject[Snapshot](resp.Body, "snapshot", "filesystemSnapshot")
	return item, resp, err
}

func (c *Client) CreateSnapshot(ctx context.Context, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodPost, "/storage/filesystem-snapshots", nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) DeleteSnapshot(ctx context.Context, objectID string, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodDelete, "/storage/filesystem-snapshots/"+url.PathEscape(objectID), nil, nil)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

// --- Object Replication ---
// HNAS REST API v9 endpoints, all under /v9/storage. {policy} and {schedule} are
// objectIds. v7 and v8 used other paths and field names, which are not supported.
//   POLICIES:    GET, POST          /object-replication/policies
//                GET, PATCH, DELETE /object-replication/policies/{policy}
//   SCHEDULES:   GET, POST          /object-replication/policies/{policy}/schedules
//                GET                /virtual-servers/{id}/object-replication/schedules
//                GET, PATCH, DELETE /object-replication/schedules/{schedule}
//   RUNS:        POST               /object-replication/policies/{policy}/start
//                POST               /object-replication/policies/{policy}/stop
//   REPORTS:     GET, DELETE        /object-replication/policies/{policy}/reports
//                GET                /object-replication/policies/{policy}/reports/last
//   PORT:        GET, PUT           /object-replication/port
//   TARGETS:     POST               /filesystems/{id}
//                GET                /filesystems/{id}/replication-snapshots

const (
	replicationPoliciesPath  = "/storage/object-replication/policies"
	replicationSchedulesPath = "/storage/object-replication/schedules"
	replicationPortPath      = "/storage/object-replication/port"
)

func replicationPolicyPath(objectID string) string {
	return replicationPoliciesPath + "/" + url.PathEscape(objectID)
}

func replicationSchedulePath(objectID string) string {
	return replicationSchedulesPath + "/" + url.PathEscape(objectID)
}

// doReplication is Do for the paths that only exist from v9 on.
func (c *Client) doReplication(ctx context.Context, method, path string, query url.Values, body any) (*Response, error) {
	if v := c.APIVersion(); v == "v7" || v == "v8" {
		return nil, fmt.Errorf("object replication needs HNAS REST API v9, but %s is selected (see --api-version)", v)
	}
	return c.Do(ctx, method, path, query, body)
}

func (c *Client) ListObjectReplicationPolicies(ctx context.Context) ([]ObjectReplicationPolicy, *Response, error) {
	resp, err := c.doReplication(ctx, http.MethodGet, replicationPoliciesPath, nil, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[ObjectReplicationPolicy](resp.Body, "objectReplicationPolicies")
	return items, resp, err
}

func (c *Client) GetObjectReplicationPolicy(ctx context.Context, objectID string) (ObjectReplicationPolicy, *Response, error) {
	resp, err := c.doReplication(ctx, http.MethodGet, replicationPolicyPath(objectID), nil, nil)
	if err != nil {
		return ObjectReplicationPolicy{}, nil, err
	}
	item, err := DecodeObject[ObjectReplicationPolicy](resp.Body, "objectReplicationPolicy")
	return item, resp, err
}

func (c *Client) CreateObjectReplicationPolicy(ctx context.Context, payload map[string]any) (*Response, error) {
	return c.doReplication(ctx, http.MethodPost, replicationPoliciesPath, nil, payload)
}

func (c *Client) UpdateObjectReplicationPolicy(ctx context.Context, objectID string, payload map[string]any) (*Response, error) {
	return c.doReplication(ctx, http.MethodPatch, replicationPolicyPath(objectID), nil, payload)
}

// DeleteObjectReplicationPolicy deletes a policy. abortRunning also stops its
// running replications, and keepLogs preserves its logs.
func (c *Client) DeleteObjectReplicationPolicy(ctx context.Context, objectID string, abortRunning, keepLogs bool) (*Response, error) {
	q := url.Values{}
	if abortRunning {
		q.Set("abortReplication", "true")
	}
	if keepLogs {
		q.Set("preserveHistory", "true")
	}
	return c.doReplication(ctx, http.MethodDelete, replicationPolicyPath(objectID), q, nil)
}

func (c *Client) listReplicationSchedules(ctx context.Context, path string) ([]ObjectReplicationSchedule, *Response, error) {
	resp, err := c.doReplication(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[ObjectReplicationSchedule](resp.Body, "objectReplicationSchedules")
	return items, resp, err
}

func (c *Client) ListReplicationSchedulesOfPolicy(ctx context.Context, policyObjectID string) ([]ObjectReplicationSchedule, *Response, error) {
	return c.listReplicationSchedules(ctx, replicationPolicyPath(policyObjectID)+"/schedules")
}

func (c *Client) ListReplicationSchedulesOfEVS(ctx context.Context, evsID string) ([]ObjectReplicationSchedule, *Response, error) {
	return c.listReplicationSchedules(ctx, "/storage/virtual-servers/"+url.PathEscape(evsID)+"/object-replication/schedules")
}

func (c *Client) GetObjectReplicationSchedule(ctx context.Context, objectID string) (ObjectReplicationSchedule, *Response, error) {
	resp, err := c.doReplication(ctx, http.MethodGet, replicationSchedulePath(objectID), nil, nil)
	if err != nil {
		return ObjectReplicationSchedule{}, nil, err
	}
	item, err := DecodeObject[ObjectReplicationSchedule](resp.Body, "objectReplicationSchedule")
	return item, resp, err
}

func (c *Client) CreateObjectReplicationSchedule(ctx context.Context, policyObjectID string, payload map[string]any) (*Response, error) {
	return c.doReplication(ctx, http.MethodPost, replicationPolicyPath(policyObjectID)+"/schedules", nil, payload)
}

func (c *Client) UpdateObjectReplicationSchedule(ctx context.Context, objectID string, payload map[string]any) (*Response, error) {
	return c.doReplication(ctx, http.MethodPatch, replicationSchedulePath(objectID), nil, payload)
}

func (c *Client) DeleteObjectReplicationSchedule(ctx context.Context, objectID string) (*Response, error) {
	return c.doReplication(ctx, http.MethodDelete, replicationSchedulePath(objectID), nil, nil)
}

func (c *Client) StartObjectReplication(ctx context.Context, policyObjectID, runType string) (*Response, error) {
	return c.doReplication(ctx, http.MethodPost, replicationPolicyPath(policyObjectID)+"/start", nil,
		map[string]any{"type": runType})
}

func (c *Client) StopObjectReplication(ctx context.Context, policyObjectID string) (*Response, error) {
	return c.doReplication(ctx, http.MethodPost, replicationPolicyPath(policyObjectID)+"/stop", nil, nil)
}

func replicationReportQuery(withLog bool) url.Values {
	q := url.Values{}
	if withLog {
		q.Set("logIncluded", "true")
	}
	return q
}

func (c *Client) GetLastObjectReplicationReport(ctx context.Context, policyObjectID string, withLog bool) (ObjectReplicationReport, *Response, error) {
	resp, err := c.doReplication(ctx, http.MethodGet, replicationPolicyPath(policyObjectID)+"/reports/last", replicationReportQuery(withLog), nil)
	if err != nil {
		return ObjectReplicationReport{}, nil, err
	}
	item, err := DecodeObject[ObjectReplicationReport](resp.Body, "objectReplicationReport")
	return item, resp, err
}

func (c *Client) ListObjectReplicationReports(ctx context.Context, policyObjectID string, withLog bool) ([]ObjectReplicationReport, *Response, error) {
	resp, err := c.doReplication(ctx, http.MethodGet, replicationPolicyPath(policyObjectID)+"/reports", replicationReportQuery(withLog), nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[ObjectReplicationReport](resp.Body, "objectReplicationReports")
	return items, resp, err
}

func (c *Client) DeleteObjectReplicationReports(ctx context.Context, policyObjectID string) (*Response, error) {
	return c.doReplication(ctx, http.MethodDelete, replicationPolicyPath(policyObjectID)+"/reports", nil, nil)
}

func (c *Client) GetObjectReplicationPort(ctx context.Context) (int64, *Response, error) {
	resp, err := c.doReplication(ctx, http.MethodGet, replicationPortPath, nil, nil)
	if err != nil {
		return 0, nil, err
	}
	var body struct {
		Port *FlexInt64 `json:"objectReplicationListeningPort"`
	}
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		return 0, resp, fmt.Errorf("decode listening port: %w", err)
	}
	if body.Port == nil {
		return 0, resp, fmt.Errorf("HNAS response has no objectReplicationListeningPort")
	}
	return int64(*body.Port), resp, nil
}

func (c *Client) SetObjectReplicationPort(ctx context.Context, port int64) (*Response, error) {
	return c.doReplication(ctx, http.MethodPut, replicationPortPath, nil, map[string]any{"port": port})
}

// ListReplicationSnapshots lists the replicated snapshots on a target filesystem.
func (c *Client) ListReplicationSnapshots(ctx context.Context, filesystemID string) ([]ReplicationSnapshot, *Response, error) {
	resp, err := c.doReplication(ctx, http.MethodGet, "/storage/filesystems/"+url.PathEscape(filesystemID)+"/replication-snapshots", nil, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[ReplicationSnapshot](resp.Body, "replicationSnapshotDetails")
	return items, resp, err
}

// SetObjectReplicationTarget marks a filesystem as an object replication target, or
// stops it being one. HNAS ignores transferAccessPoints when enable is true.
func (c *Client) SetObjectReplicationTarget(ctx context.Context, filesystemID string, enable, transferAccessPoints bool) (*Response, error) {
	return c.Do(ctx, http.MethodPost, "/storage/filesystems/"+url.PathEscape(filesystemID), nil,
		map[string]any{"enable": enable, "enableTransferAccessPoint": transferAccessPoints})
}

// --- Virtual Volumes (V-VOLs) ---
// HNAS REST API endpoints:
//   v8/v9 LIST: GET    /v{N}/storage/filesystems/{filesystemId}/virtual-volumes[?name=...]
//   v7    LIST: GET    /v7/storage/virtual-volumes/{virtualServerId}/{filesystemId}[?name=...]
//   CREATE:     POST   /v{N}/storage/virtual-volumes
//   UPDATE:     PATCH  /v{N}/storage/virtual-volumes/{objectId}
//   DELETE:     DELETE /v{N}/storage/virtual-volumes/{objectId}

func (c *Client) listVirtualVolumesForFS(ctx context.Context, evsID, fsID, name string) ([]VirtualVolume, *Response, error) {
	q := url.Values{}
	if name != "" {
		q.Set("name", name)
	}
	var primary, fallback string
	if c.apiVersionNum() > 7 || evsID == "" {
		primary = "/storage/filesystems/" + url.PathEscape(fsID) + "/virtual-volumes"
		if evsID != "" {
			fallback = "/storage/virtual-volumes/" + url.PathEscape(evsID) + "/" + url.PathEscape(fsID)
		}
	} else {
		primary = "/storage/virtual-volumes/" + url.PathEscape(evsID) + "/" + url.PathEscape(fsID)
		fallback = "/storage/filesystems/" + url.PathEscape(fsID) + "/virtual-volumes"
	}
	resp, err := c.doWithFallback(ctx, http.MethodGet, primary, fallback, q, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[VirtualVolume](resp.Body, "virtualVolumes", "virtual-volumes")
	return items, resp, err
}

func (c *Client) ListVirtualVolumes(ctx context.Context, evsID, fsID, name string, concurrency int) ([]VirtualVolume, *Response, error) {
	if fsID != "" {
		return c.listVirtualVolumesForFS(ctx, evsID, fsID, name)
	}

	fses, _, err := c.ListFilesystems(ctx, evsID, "")
	if err != nil {
		return nil, nil, fmt.Errorf("list filesystems for virtual volumes: %w", err)
	}
	if len(fses) == 0 {
		return nil, &Response{Body: []byte(`{"virtualVolumes":[]}`)}, nil
	}

	results := pool.Map(ctx, fses, concurrency, func(cCtx context.Context, f Filesystem) ([]VirtualVolume, error) {
		vvols, _, err := c.listVirtualVolumesForFS(cCtx, f.CanonicalEVS(), f.CanonicalID(), name)
		return vvols, err
	})

	all := make([]VirtualVolume, 0)
	var firstErr error
	anyOK := false
	for _, r := range results {
		if r.Err != nil {
			if IsUnauthorized(r.Err) {
				return nil, nil, r.Err
			}
			if firstErr == nil {
				firstErr = r.Err
			}
			continue
		}
		anyOK = true
		all = append(all, r.Value...)
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !anyOK && firstErr != nil {
		return nil, nil, firstErr
	}
	raw, _ := json.Marshal(map[string]any{"virtualVolumes": all})
	return all, &Response{StatusCode: http.StatusOK, Body: raw}, nil
}

func (c *Client) GetVirtualVolume(ctx context.Context, objectID string) (VirtualVolume, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/virtual-volumes/"+url.PathEscape(objectID), nil, nil)
	if err != nil {
		return VirtualVolume{}, nil, err
	}
	item, err := DecodeObject[VirtualVolume](resp.Body, "virtualVolume")
	return item, resp, err
}

func (c *Client) CreateVirtualVolume(ctx context.Context, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodPost, "/storage/virtual-volumes", nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) DeleteVirtualVolume(ctx context.Context, objectID string, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodDelete, "/storage/virtual-volumes/"+url.PathEscape(objectID), nil, nil)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

// --- Quotas ---
// HNAS REST API v8/v9 endpoints:
//   LIST (V-VOL): GET    /v{N}/storage/virtual-volumes/{virtualVolumeObjectId}/quotas[?targetType=VIRTUAL_VOLUME]
//   LIST (FS):    GET    /v{N}/storage/filesystems/{filesystemId}/quotas
//   CREATE:       POST   /v{N}/storage/virtual-volumes/{virtualVolumeObjectId}/quotas
//   UPDATE:       PATCH  /v{N}/storage/quotas/{quotaObjectId}
//   DELETE:       DELETE /v{N}/storage/quotas/{quotaObjectId}

func (c *Client) ListQuotas(ctx context.Context, fsID, vvolObjectID, targetType string) ([]Quota, *Response, error) {
	q := url.Values{}
	if targetType != "" {
		q.Set("targetType", targetType)
	}
	var path string
	switch {
	case vvolObjectID != "":
		path = "/storage/virtual-volumes/" + url.PathEscape(vvolObjectID) + "/quotas"
	case fsID != "":
		path = "/storage/filesystems/" + url.PathEscape(fsID) + "/quotas"
	default:
		return nil, nil, fmt.Errorf("specify --vvol <virtual-volume-object-id> or --fs <filesystem-id> to list quotas")
	}

	resp, err := c.Do(ctx, http.MethodGet, path, q, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[Quota](resp.Body, "quotas")
	if err == nil && len(items) == 0 && vvolObjectID != "" {
		// Handle v7 single-object response: {"virtualVolumeQuota": {"quota": {...}}} or typo "virtualVolumQuota"
		single, serr := DecodeObject[Quota](resp.Body, "virtualVolumeQuota", "virtualVolumQuota", "quota")
		if serr == nil && (single.CanonicalLimit() > 0 || single.Quota != nil) {
			if single.VirtualVolumeID == "" {
				single.VirtualVolumeID = FlexID(vvolObjectID)
			}
			items = []Quota{single}
		}
	}
	return items, resp, err
}

func (c *Client) GetQuota(ctx context.Context, quotaObjectID string) (Quota, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/quotas/"+url.PathEscape(quotaObjectID), nil, nil)
	if err != nil {
		return Quota{}, nil, err
	}
	item, err := DecodeObject[Quota](resp.Body, "quota")
	return item, resp, err
}

func (c *Client) CreateQuota(ctx context.Context, vvolObjectID string, payload map[string]any, wait bool) (*Response, error) {
	if vvolObjectID == "" {
		return nil, fmt.Errorf("--vvol <virtual-volume-object-id> is required to create a quota")
	}
	resp, err := c.Do(ctx, http.MethodPost, "/storage/virtual-volumes/"+url.PathEscape(vvolObjectID)+"/quotas", nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) UpdateQuota(ctx context.Context, quotaObjectID string, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodPatch, "/storage/quotas/"+url.PathEscape(quotaObjectID), nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) DeleteQuota(ctx context.Context, quotaObjectID string, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodDelete, "/storage/quotas/"+url.PathEscape(quotaObjectID), nil, nil)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

// --- System Drives ---

func (c *Client) ListSystemDrives(ctx context.Context) ([]SystemDrive, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/system-drives", nil, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[SystemDrive](resp.Body, "systemDrives", "system-drives")
	return items, resp, err
}

func (c *Client) GetSystemDrive(ctx context.Context, id string) (SystemDrive, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/system-drives/"+url.PathEscape(id), nil, nil)
	if err == nil {
		item, derr := DecodeObject[SystemDrive](resp.Body, "systemDrive")
		return item, resp, derr
	}
	if !IsNotFound(err) {
		return SystemDrive{}, nil, err
	}
	q := url.Values{}
	q.Set("systemDriveId", id)
	resp, err = c.Do(ctx, http.MethodGet, "/storage/system-drives", q, nil)
	if err != nil {
		return SystemDrive{}, nil, err
	}
	items, err := DecodeList[SystemDrive](resp.Body, "systemDrives")
	if err != nil {
		return SystemDrive{}, nil, err
	}
	if len(items) == 0 {
		return SystemDrive{}, nil, &APIError{
			StatusCode: http.StatusNotFound,
			Method:     http.MethodGet,
			URL:        "/storage/system-drives?systemDriveId=" + id,
			Message:    fmt.Sprintf("system drive %q not found", id),
		}
	}
	return items[0], resp, nil
}

// --- Concurrent Cluster Summary ---

// FetchClusterSummary queries nodes, virtual servers, storage pools, filesystems, and system drives
// concurrently over the pooled HTTP/2 connection for minimal wall-clock latency.
func (c *Client) FetchClusterSummary(ctx context.Context, concurrency int) (*ClusterSummary, error) {
	start := time.Now()
	summary := &ClusterSummary{}
	var mu sync.Mutex

	addWarning := func(section string, err error) {
		mu.Lock()
		summary.Warnings = append(summary.Warnings, fmt.Sprintf("%s: %v", section, err))
		mu.Unlock()
	}

	tasks := []func(context.Context) error{
		func(ctx context.Context) error {
			nodes, _, err := c.ListNodes(ctx)
			if err != nil {
				addWarning("nodes", err)
				return err
			}
			mu.Lock()
			summary.Nodes = nodes
			mu.Unlock()
			return nil
		},
		func(ctx context.Context) error {
			evs, _, err := c.ListVirtualServers(ctx)
			if err != nil {
				addWarning("virtual-servers", err)
				return err
			}
			mu.Lock()
			summary.VirtualServers = evs
			mu.Unlock()
			return nil
		},
		func(ctx context.Context) error {
			pools, _, err := c.ListStoragePools(ctx)
			if err != nil {
				addWarning("storage-pools", err)
				return err
			}
			mu.Lock()
			summary.StoragePools = pools
			mu.Unlock()
			return nil
		},
		func(ctx context.Context) error {
			fs, _, err := c.ListFilesystems(ctx, "", "")
			if err != nil {
				addWarning("filesystems", err)
				return err
			}
			mu.Lock()
			summary.Filesystems = fs
			mu.Unlock()
			return nil
		},
		func(ctx context.Context) error {
			drives, _, err := c.ListSystemDrives(ctx)
			if err != nil {
				addWarning("system-drives", err)
				return err
			}
			mu.Lock()
			summary.SystemDrives = drives
			mu.Unlock()
			return nil
		},
	}

	if concurrency <= 0 {
		concurrency = len(tasks)
	}
	errs := pool.Do(ctx, concurrency, tasks)
	summary.ElapsedMs = time.Since(start).Milliseconds()

	allFailed := true
	var firstErr error
	for _, e := range errs {
		if e == nil {
			allFailed = false
		} else if firstErr == nil {
			firstErr = e
		}
	}
	if allFailed && firstErr != nil {
		return nil, firstErr
	}
	return summary, nil
}
