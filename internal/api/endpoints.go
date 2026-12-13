package api

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/n8patty/hnasctl/internal/pool"
)

// doWithFallback tries primaryPath first; if the HNAS firmware returns 404 Not Found,
// it transparently retries fallbackPath (supporting HNAS v7/v8/v9 path variations).
func (c *Client) doWithFallback(ctx context.Context, method, primaryPath, fallbackPath string, query url.Values, body any) (*Response, error) {
	resp, err := c.Do(ctx, method, primaryPath, query, body)
	if err != nil && fallbackPath != "" && IsNotFound(err) {
		return c.Do(ctx, method, fallbackPath, query, body)
	}
	return resp, err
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
	resp, err := c.doWithFallback(ctx, http.MethodGet, "/storage/virtual-servers", "/storage/evs", nil, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[VirtualServer](resp.Body, "virtualServers", "evs", "virtual-servers")
	return items, resp, err
}

func (c *Client) GetVirtualServer(ctx context.Context, id string) (VirtualServer, *Response, error) {
	esc := url.PathEscape(id)
	resp, err := c.doWithFallback(ctx, http.MethodGet, "/storage/virtual-servers/"+esc, "/storage/evs/"+esc, nil, nil)
	if err != nil {
		return VirtualServer{}, nil, err
	}
	item, err := DecodeObject[VirtualServer](resp.Body, "virtualServer", "evs")
	return item, resp, err
}

func (c *Client) CreateVirtualServer(ctx context.Context, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.doWithFallback(ctx, http.MethodPost, "/storage/virtual-servers", "/storage/evs", nil, payload)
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
	resp, err := c.doWithFallback(ctx, http.MethodPut, "/storage/virtual-servers/"+esc, "/storage/evs/"+esc, nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) DeleteVirtualServer(ctx context.Context, id string, wait bool) (*Response, error) {
	esc := url.PathEscape(id)
	resp, err := c.doWithFallback(ctx, http.MethodDelete, "/storage/virtual-servers/"+esc, "/storage/evs/"+esc, nil, nil)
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
	resp, err := c.doWithFallback(ctx, http.MethodPost,
		"/storage/virtual-servers/"+esc+"/"+action,
		"/storage/evs/"+esc+"/"+action,
		nil, map[string]any{"enabled": enable})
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
	resp, err := c.doWithFallback(ctx, http.MethodGet, "/storage/storage-pools/"+esc, "/storage/spans/"+esc, nil, nil)
	if err != nil {
		return StoragePool{}, nil, err
	}
	item, err := DecodeObject[StoragePool](resp.Body, "storagePool", "span")
	return item, resp, err
}

// --- Filesystems ---

func (c *Client) ListFilesystems(ctx context.Context, evsID string) ([]Filesystem, *Response, error) {
	q := url.Values{}
	if evsID != "" {
		q.Set("evsId", evsID)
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

func (c *Client) ExpandFilesystem(ctx context.Context, id string, capacityBytes int64, wait bool) (*Response, error) {
	esc := url.PathEscape(id)
	payload := map[string]any{"capacity": capacityBytes}
	resp, err := c.doWithFallback(ctx, http.MethodPost,
		"/storage/filesystems/"+esc+"/expand",
		"/storage/filesystems/"+esc,
		nil, payload)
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
	payload := map[string]any{"readOnly": readOnly}
	resp, err := c.Do(ctx, http.MethodPost, "/storage/filesystems/"+esc+"/mount", nil, payload)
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
	payload := map[string]any{"force": force}
	resp, err := c.Do(ctx, http.MethodPost, "/storage/filesystems/"+esc+"/unmount", nil, payload)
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

func (c *Client) ListCIFSShares(ctx context.Context, evsID, fsID string) ([]CIFSShare, *Response, error) {
	q := url.Values{}
	if evsID != "" {
		q.Set("evsId", evsID)
	}
	if fsID != "" {
		q.Set("filesystemId", fsID)
	}
	resp, err := c.doWithFallback(ctx, http.MethodGet, "/storage/cifs-shares", "/storage/shares", q, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[CIFSShare](resp.Body, "cifsShares", "shares", "cifs-shares")
	return items, resp, err
}

func (c *Client) GetCIFSShare(ctx context.Context, id string) (CIFSShare, *Response, error) {
	esc := url.PathEscape(id)
	resp, err := c.doWithFallback(ctx, http.MethodGet, "/storage/cifs-shares/"+esc, "/storage/shares/"+esc, nil, nil)
	if err != nil {
		return CIFSShare{}, nil, err
	}
	item, err := DecodeObject[CIFSShare](resp.Body, "cifsShare", "share")
	return item, resp, err
}

func (c *Client) CreateCIFSShare(ctx context.Context, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.doWithFallback(ctx, http.MethodPost, "/storage/cifs-shares", "/storage/shares", nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) UpdateCIFSShare(ctx context.Context, id string, payload map[string]any, wait bool) (*Response, error) {
	esc := url.PathEscape(id)
	resp, err := c.doWithFallback(ctx, http.MethodPut, "/storage/cifs-shares/"+esc, "/storage/shares/"+esc, nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) DeleteCIFSShare(ctx context.Context, id string, wait bool) (*Response, error) {
	esc := url.PathEscape(id)
	resp, err := c.doWithFallback(ctx, http.MethodDelete, "/storage/cifs-shares/"+esc, "/storage/shares/"+esc, nil, nil)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

// --- NFS Exports ---

func (c *Client) ListNFSExports(ctx context.Context, evsID, fsID string) ([]NFSExport, *Response, error) {
	q := url.Values{}
	if evsID != "" {
		q.Set("evsId", evsID)
	}
	if fsID != "" {
		q.Set("filesystemId", fsID)
	}
	resp, err := c.doWithFallback(ctx, http.MethodGet, "/storage/nfs-exports", "/storage/exports", q, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[NFSExport](resp.Body, "nfsExports", "exports", "nfs-exports")
	return items, resp, err
}

func (c *Client) GetNFSExport(ctx context.Context, id string) (NFSExport, *Response, error) {
	esc := url.PathEscape(id)
	resp, err := c.doWithFallback(ctx, http.MethodGet, "/storage/nfs-exports/"+esc, "/storage/exports/"+esc, nil, nil)
	if err != nil {
		return NFSExport{}, nil, err
	}
	item, err := DecodeObject[NFSExport](resp.Body, "nfsExport", "export")
	return item, resp, err
}

func (c *Client) CreateNFSExport(ctx context.Context, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.doWithFallback(ctx, http.MethodPost, "/storage/nfs-exports", "/storage/exports", nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) UpdateNFSExport(ctx context.Context, id string, payload map[string]any, wait bool) (*Response, error) {
	esc := url.PathEscape(id)
	resp, err := c.doWithFallback(ctx, http.MethodPut, "/storage/nfs-exports/"+esc, "/storage/exports/"+esc, nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) DeleteNFSExport(ctx context.Context, id string, wait bool) (*Response, error) {
	esc := url.PathEscape(id)
	resp, err := c.doWithFallback(ctx, http.MethodDelete, "/storage/nfs-exports/"+esc, "/storage/exports/"+esc, nil, nil)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

// --- Snapshots ---

func (c *Client) ListSnapshots(ctx context.Context, fsID string) ([]Snapshot, *Response, error) {
	q := url.Values{}
	if fsID != "" {
		q.Set("filesystemId", fsID)
	}
	resp, err := c.Do(ctx, http.MethodGet, "/storage/snapshots", q, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[Snapshot](resp.Body, "snapshots")
	return items, resp, err
}

func (c *Client) GetSnapshot(ctx context.Context, id string) (Snapshot, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/snapshots/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return Snapshot{}, nil, err
	}
	item, err := DecodeObject[Snapshot](resp.Body, "snapshot")
	return item, resp, err
}

func (c *Client) CreateSnapshot(ctx context.Context, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodPost, "/storage/snapshots", nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) DeleteSnapshot(ctx context.Context, id string, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodDelete, "/storage/snapshots/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

// --- Virtual Volumes (V-VOLs) ---

func (c *Client) ListVirtualVolumes(ctx context.Context, fsID string) ([]VirtualVolume, *Response, error) {
	q := url.Values{}
	if fsID != "" {
		q.Set("filesystemId", fsID)
	}
	resp, err := c.Do(ctx, http.MethodGet, "/storage/virtual-volumes", q, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[VirtualVolume](resp.Body, "virtualVolumes", "virtual-volumes")
	return items, resp, err
}

func (c *Client) GetVirtualVolume(ctx context.Context, id string) (VirtualVolume, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/virtual-volumes/"+url.PathEscape(id), nil, nil)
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

func (c *Client) DeleteVirtualVolume(ctx context.Context, id string, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodDelete, "/storage/virtual-volumes/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

// --- Quotas ---

func (c *Client) ListQuotas(ctx context.Context, fsID, vvolID string) ([]Quota, *Response, error) {
	q := url.Values{}
	if fsID != "" {
		q.Set("filesystemId", fsID)
	}
	if vvolID != "" {
		q.Set("virtualVolumeId", vvolID)
	}
	resp, err := c.Do(ctx, http.MethodGet, "/storage/quotas", q, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[Quota](resp.Body, "quotas")
	return items, resp, err
}

func (c *Client) GetQuota(ctx context.Context, id string) (Quota, *Response, error) {
	resp, err := c.Do(ctx, http.MethodGet, "/storage/quotas/"+url.PathEscape(id), nil, nil)
	if err != nil {
		return Quota{}, nil, err
	}
	item, err := DecodeObject[Quota](resp.Body, "quota")
	return item, resp, err
}

func (c *Client) CreateQuota(ctx context.Context, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodPost, "/storage/quotas", nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) UpdateQuota(ctx context.Context, id string, payload map[string]any, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodPut, "/storage/quotas/"+url.PathEscape(id), nil, payload)
	if err != nil {
		return nil, err
	}
	if wait {
		return c.WaitIfAccepted(ctx, resp, time.Second)
	}
	return resp, nil
}

func (c *Client) DeleteQuota(ctx context.Context, id string, wait bool) (*Response, error) {
	resp, err := c.Do(ctx, http.MethodDelete, "/storage/quotas/"+url.PathEscape(id), nil, nil)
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
	if err != nil {
		return SystemDrive{}, nil, err
	}
	item, err := DecodeObject[SystemDrive](resp.Body, "systemDrive")
	return item, resp, err
}

// --- Events ---

func (c *Client) ListEvents(ctx context.Context, severity string, limit int) ([]Event, *Response, error) {
	q := url.Values{}
	if severity != "" {
		q.Set("severity", severity)
	}
	if limit > 0 {
		q.Set("limit", fmt.Sprintf("%d", limit))
	}
	resp, err := c.doWithFallback(ctx, http.MethodGet, "/storage/events", "/events", q, nil)
	if err != nil {
		return nil, nil, err
	}
	items, err := DecodeList[Event](resp.Body, "events", "logs")
	return items, resp, err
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
			fs, _, err := c.ListFilesystems(ctx, "")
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

	// If every single endpoint failed (e.g., unreachable host or invalid API key), return the first error.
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
