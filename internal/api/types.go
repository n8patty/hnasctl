package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// FlexID decodes JSON strings, integers, or floats into a canonical string identifier.
// HNAS REST API versions v7/v8/v9 vary between integer and string IDs across resources.
type FlexID string

func (f *FlexID) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = ""
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*f = FlexID(s)
		return nil
	}
	var num json.Number
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&num); err != nil {
		return err
	}
	*f = FlexID(num.String())
	return nil
}

func (f FlexID) String() string {
	return string(f)
}

// FlexInt64 decodes JSON numbers or numeric strings into int64.
type FlexInt64 int64

func (f *FlexInt64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = 0
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err == nil {
			*f = FlexInt64(v)
			return nil
		}
		fv, ferr := strconv.ParseFloat(s, 64)
		if ferr != nil {
			return err
		}
		*f = FlexInt64(math.Round(fv))
		return nil
	}
	var v int64
	if err := json.Unmarshal(trimmed, &v); err == nil {
		*f = FlexInt64(v)
		return nil
	}
	var fv float64
	if err := json.Unmarshal(trimmed, &fv); err != nil {
		return err
	}
	*f = FlexInt64(math.Round(fv))
	return nil
}

// FlexFloat64 decodes JSON numbers or numeric strings into float64.
type FlexFloat64 float64

func (f *FlexFloat64) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = 0
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(strings.TrimSuffix(s, "%"))
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return err
		}
		*f = FlexFloat64(v)
		return nil
	}
	var v float64
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	*f = FlexFloat64(v)
	return nil
}

// ParseByteSize parses human-readable capacities such as "500G", "2TiB", "100MB", or raw byte integers.
func ParseByteSize(input string) (int64, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return 0, fmt.Errorf("empty size value")
	}

	i := 0
	for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || s[i] == '.' || s[i] == '_') {
		i++
	}
	numStr := strings.ReplaceAll(s[:i], "_", "")
	unit := strings.ToUpper(strings.TrimSpace(s[i:]))
	if numStr == "" {
		return 0, fmt.Errorf("invalid byte size %q", input)
	}

	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil || val < 0 {
		return 0, fmt.Errorf("invalid byte size %q", input)
	}

	var mult float64 = 1
	switch unit {
	case "", "B":
		mult = 1
	case "K", "KB", "KIB":
		mult = 1024
	case "M", "MB", "MIB":
		mult = 1024 * 1024
	case "G", "GB", "GIB":
		mult = 1024 * 1024 * 1024
	case "T", "TB", "TIB":
		mult = 1024 * 1024 * 1024 * 1024
	case "P", "PB", "PIB":
		mult = 1024 * 1024 * 1024 * 1024 * 1024
	default:
		return 0, fmt.Errorf("unknown size unit %q in %q (use B, K/KiB, M/MiB, G/GiB, T/TiB, P/PiB)", unit, input)
	}

	product := math.Round(val * mult)
	if math.IsNaN(product) || math.IsInf(product, 0) || product > float64(math.MaxInt64) {
		return 0, fmt.Errorf("byte size %q overflows int64", input)
	}
	return int64(product), nil
}

// DecodeList decodes an HNAS REST list response which may be either a bare JSON array
// or a JSON object containing an array under one of keys (or any single array field).
func DecodeList[T any](raw []byte, keys ...string) ([]T, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}

	if trimmed[0] == '[' {
		var items []T
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("decode list: %w", err)
		}
		return items, nil
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return nil, fmt.Errorf("decode list envelope: %w", err)
	}

	allKeys := make([]string, 0, len(keys)+4)
	allKeys = append(allKeys, keys...)
	allKeys = append(allKeys, "items", "data", "results", "entries")

	for _, k := range allKeys {
		if v, ok := obj[k]; ok {
			vt := bytes.TrimSpace(v)
			if len(vt) > 0 && vt[0] == '[' {
				var items []T
				if err := json.Unmarshal(vt, &items); err != nil {
					return nil, fmt.Errorf("decode list field %q: %w", k, err)
				}
				return items, nil
			}
		}
	}

	sortedKeys := make([]string, 0, len(obj))
	for k := range obj {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)
	for _, k := range sortedKeys {
		v := obj[k]
		vt := bytes.TrimSpace(v)
		if len(vt) > 0 && vt[0] == '[' {
			var items []T
			if err := json.Unmarshal(vt, &items); err != nil {
				return nil, fmt.Errorf("decode list field %q: %w", k, err)
			}
			return items, nil
		}
	}

	return nil, nil
}

// DecodeObject decodes a single resource object, unwrapping single-key envelopes if needed.
func DecodeObject[T any](raw []byte, keys ...string) (T, error) {
	var zero T
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return zero, nil
	}

	var env map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &env); err == nil {
		for _, k := range keys {
			if v, ok := env[k]; ok {
				vt := bytes.TrimSpace(v)
				if len(vt) > 0 && vt[0] == '{' {
					var item T
					if err := json.Unmarshal(vt, &item); err != nil {
						return zero, fmt.Errorf("decode object field %q: %w", k, err)
					}
					return item, nil
				}
			}
		}
	}

	var item T
	if err := json.Unmarshal(trimmed, &item); err != nil {
		return zero, fmt.Errorf("decode object: %w", err)
	}
	return item, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// Node represents an HNAS cluster node (/storage/nodes).
type Node struct {
	ObjectID        FlexID `json:"objectId,omitempty"`
	ID              FlexID `json:"id,omitempty"`
	NodeID          FlexID `json:"nodeId,omitempty"`
	ClusterNodeID   FlexID `json:"clusterNodeId,omitempty"`
	Name            string `json:"name,omitempty"`
	NodeName        string `json:"nodeName,omitempty"`
	Model           string `json:"model,omitempty"`
	HardwareModel   string `json:"hardwareModel,omitempty"`
	Status          string `json:"status,omitempty"`
	NodeStatus      string `json:"nodeStatus,omitempty"`
	HardwareState   string `json:"hardwareState,omitempty"`
	Health          string `json:"health,omitempty"`
	FirmwareVersion string `json:"firmwareVersion,omitempty"`
	OSVersion       string `json:"osVersion,omitempty"`
	IPAddress       string `json:"ipAddress,omitempty"`
	ClusterName     string `json:"clusterName,omitempty"`
	SerialNumber    string `json:"serialNumber,omitempty"`
	Uptime          string `json:"uptime,omitempty"`
}

func (n Node) CanonicalID() string {
	return firstNonEmpty(n.NodeID.String(), n.ClusterNodeID.String(), n.ObjectID.String(), n.ID.String())
}
func (n Node) CanonicalName() string    { return firstNonEmpty(n.Name, n.NodeName) }
func (n Node) CanonicalModel() string   { return firstNonEmpty(n.Model, n.HardwareModel) }
func (n Node) CanonicalStatus() string  { return firstNonEmpty(n.Status, n.NodeStatus) }
func (n Node) CanonicalHealth() string  { return firstNonEmpty(n.HardwareState, n.Health) }
func (n Node) CanonicalVersion() string { return firstNonEmpty(n.FirmwareVersion, n.OSVersion) }

// VirtualServer represents an Enterprise Virtual Server (EVS) (/storage/virtual-servers).
type VirtualServer struct {
	ObjectID        FlexID   `json:"objectId,omitempty"`
	ID              FlexID   `json:"id,omitempty"`
	VirtualServerID FlexID   `json:"virtualServerId,omitempty"`
	EVSId           FlexID   `json:"evsId,omitempty"`
	Name            string   `json:"name,omitempty"`
	Label           string   `json:"label,omitempty"`
	Status          string   `json:"status,omitempty"`
	OnlineStatus    string   `json:"onlineStatus,omitempty"`
	AdminStatus     string   `json:"adminStatus,omitempty"`
	Enabled         *bool    `json:"enabled,omitempty"`
	NodeID          FlexID   `json:"nodeId,omitempty"`
	ClusterNodeID   FlexID   `json:"clusterNodeId,omitempty"`
	IPAddress       string   `json:"ipAddress,omitempty"`
	IPAddresses     []string `json:"ipAddresses,omitempty"`
	SecurityContext string   `json:"securityContext,omitempty"`
	Description     string   `json:"description,omitempty"`
}

func (v VirtualServer) CanonicalID() string {
	return firstNonEmpty(v.VirtualServerID.String(), v.EVSId.String(), v.ObjectID.String(), v.ID.String())
}
func (v VirtualServer) CanonicalObjectID() string {
	return firstNonEmpty(v.ObjectID.String(), v.VirtualServerID.String(), v.EVSId.String(), v.ID.String())
}
func (v VirtualServer) CanonicalName() string { return firstNonEmpty(v.Name, v.Label) }
func (v VirtualServer) CanonicalNode() string {
	return firstNonEmpty(v.NodeID.String(), v.ClusterNodeID.String())
}
func (v VirtualServer) CanonicalStatus() string {
	if s := firstNonEmpty(v.Status, v.OnlineStatus, v.AdminStatus); s != "" {
		return s
	}
	if v.Enabled != nil {
		if *v.Enabled {
			return "ENABLED"
		}
		return "DISABLED"
	}
	return ""
}
func (v VirtualServer) CanonicalIPs() string {
	if len(v.IPAddresses) > 0 {
		return strings.Join(v.IPAddresses, ",")
	}
	return v.IPAddress
}

// StoragePool represents an HNAS storage pool / span (/storage/storage-pools).
type StoragePool struct {
	ObjectID         FlexID      `json:"objectId,omitempty"`
	ID               FlexID      `json:"id,omitempty"`
	SpanID           FlexID      `json:"spanId,omitempty"`
	PoolID           FlexID      `json:"storagePoolId,omitempty"`
	Name             string      `json:"name,omitempty"`
	Label            string      `json:"label,omitempty"`
	Status           string      `json:"status,omitempty"`
	IsHealthy        *bool       `json:"isHealthy,omitempty"`
	Health           string      `json:"health,omitempty"`
	Tier             string      `json:"tier,omitempty"`
	CapacityBytes    FlexInt64   `json:"capacity,omitempty"`
	TotalCapacity    FlexInt64   `json:"totalCapacity,omitempty"`
	FreeBytes        FlexInt64   `json:"freeCapacity,omitempty"`
	AvailableBytes   FlexInt64   `json:"availableCapacity,omitempty"`
	UsedBytes        FlexInt64   `json:"usedCapacity,omitempty"`
	UsedPercent      FlexFloat64 `json:"usedPercent,omitempty"`
	ChunkSize        FlexInt64   `json:"chunkSize,omitempty"`
	SystemDriveCount FlexInt64   `json:"systemDriveCount,omitempty"`
	FilesystemCount  FlexInt64   `json:"filesystemCount,omitempty"`
}

func (p StoragePool) CanonicalID() string {
	return firstNonEmpty(p.PoolID.String(), p.SpanID.String(), p.ObjectID.String(), p.ID.String())
}
func (p StoragePool) CanonicalName() string { return firstNonEmpty(p.Label, p.Name) }
func (p StoragePool) TotalBytes() int64 {
	if p.TotalCapacity > 0 {
		return int64(p.TotalCapacity)
	}
	return int64(p.CapacityBytes)
}
func (p StoragePool) FreeSpaceBytes() int64 {
	if p.FreeBytes > 0 {
		return int64(p.FreeBytes)
	}
	if p.AvailableBytes > 0 {
		return int64(p.AvailableBytes)
	}
	if tot := p.TotalBytes(); tot > 0 && p.UsedBytes > 0 {
		return tot - int64(p.UsedBytes)
	}
	return 0
}
func (p StoragePool) UsedSpaceBytes() int64 {
	if p.UsedBytes > 0 {
		return int64(p.UsedBytes)
	}
	if tot := p.TotalBytes(); tot > 0 {
		free := p.FreeSpaceBytes()
		if free >= 0 && tot >= free {
			return tot - free
		}
	}
	return 0
}
func (p StoragePool) PercentUsed() float64 {
	if p.UsedPercent > 0 {
		return float64(p.UsedPercent)
	}
	tot := p.TotalBytes()
	if tot <= 0 {
		return 0
	}
	return float64(p.UsedSpaceBytes()) * 100.0 / float64(tot)
}
func (p StoragePool) CanonicalHealth() string {
	if s := firstNonEmpty(p.Health, p.Status); s != "" {
		return s
	}
	if p.IsHealthy != nil {
		if *p.IsHealthy {
			return "HEALTHY"
		}
		return "UNHEALTHY"
	}
	return ""
}

// Filesystem represents an HNAS file system (/storage/filesystems).
type Filesystem struct {
	ObjectID        FlexID      `json:"objectId,omitempty"`
	ID              FlexID      `json:"id,omitempty"`
	FilesystemID    FlexID      `json:"filesystemId,omitempty"`
	Label           string      `json:"label,omitempty"`
	Name            string      `json:"name,omitempty"`
	Status          string      `json:"status,omitempty"`
	MountStatus     string      `json:"mountStatus,omitempty"`
	Mounted         *bool       `json:"mounted,omitempty"`
	EVSId           FlexID      `json:"evsId,omitempty"`
	VirtualServerID FlexID      `json:"virtualServerId,omitempty"`
	EVSName         string      `json:"evsName,omitempty"`
	SpanID          FlexID      `json:"spanId,omitempty"`
	StoragePoolID   FlexID      `json:"storagePoolId,omitempty"`
	SpanLabel       string      `json:"spanLabel,omitempty"`
	CapacityBytes   FlexInt64   `json:"capacity,omitempty"`
	TotalCapacity   FlexInt64   `json:"totalCapacity,omitempty"`
	FreeBytes       FlexInt64   `json:"freeCapacity,omitempty"`
	AvailableBytes  FlexInt64   `json:"availableCapacity,omitempty"`
	UsedBytes       FlexInt64   `json:"usedCapacity,omitempty"`
	UsedPercent     FlexFloat64 `json:"usedPercent,omitempty"`
	BlockSize       FlexInt64   `json:"blockSize,omitempty"`
	Format          string      `json:"format,omitempty"`
	ReadOnly        bool        `json:"readOnly,omitempty"`
	ThinProvisioned bool        `json:"thinProvisioned,omitempty"`
	DedupEnabled    bool        `json:"dedupEnabled,omitempty"`
}

func (fs Filesystem) CanonicalID() string {
	return firstNonEmpty(fs.ObjectID.String(), fs.FilesystemID.String(), fs.ID.String())
}
func (fs Filesystem) CanonicalName() string { return firstNonEmpty(fs.Label, fs.Name) }
func (fs Filesystem) CanonicalEVS() string {
	return firstNonEmpty(fs.VirtualServerID.String(), fs.EVSId.String(), fs.EVSName)
}
func (fs Filesystem) CanonicalPool() string {
	return firstNonEmpty(fs.SpanLabel, fs.StoragePoolID.String(), fs.SpanID.String())
}
func (fs Filesystem) CanonicalStatus() string {
	if s := firstNonEmpty(fs.Status, fs.MountStatus); s != "" {
		return s
	}
	if fs.Mounted != nil {
		if *fs.Mounted {
			return "MOUNTED"
		}
		return "NOT_MOUNTED"
	}
	return ""
}
func (fs Filesystem) TotalBytes() int64 {
	if fs.TotalCapacity > 0 {
		return int64(fs.TotalCapacity)
	}
	return int64(fs.CapacityBytes)
}
func (fs Filesystem) FreeSpaceBytes() int64 {
	if fs.FreeBytes > 0 {
		return int64(fs.FreeBytes)
	}
	if fs.AvailableBytes > 0 {
		return int64(fs.AvailableBytes)
	}
	if tot := fs.TotalBytes(); tot > 0 && fs.UsedBytes > 0 {
		return tot - int64(fs.UsedBytes)
	}
	return 0
}
func (fs Filesystem) UsedSpaceBytes() int64 {
	if fs.UsedBytes > 0 {
		return int64(fs.UsedBytes)
	}
	if tot := fs.TotalBytes(); tot > 0 {
		free := fs.FreeSpaceBytes()
		if free >= 0 && tot >= free {
			return tot - free
		}
	}
	return 0
}
func (fs Filesystem) PercentUsed() float64 {
	if fs.UsedPercent > 0 {
		return float64(fs.UsedPercent)
	}
	tot := fs.TotalBytes()
	if tot <= 0 {
		return 0
	}
	return float64(fs.UsedSpaceBytes()) * 100.0 / float64(tot)
}

// ShareSettings represents the nested "settings" object returned on HNAS filesystemShares (CIFS & NFS).
type ShareSettings struct {
	AccessConfig                       string `json:"accessConfig,omitempty"`
	SnapshotOption                     string `json:"snapshotOption,omitempty"`
	TransferToReplicationTargetSetting string `json:"transferToReplicationTargetSetting,omitempty"`
	LocalReadCacheOption               string `json:"localReadCacheOption,omitempty"`
	Comment                            string `json:"comment,omitempty"`
	CacheOption                        string `json:"cacheOption,omitempty"`
	MaxConcurrentUsers                 int    `json:"maxConcurrentUsers,omitempty"`
	UserHomeDirectoryMode              string `json:"userHomeDirectoryMode,omitempty"`
	UserHomeDirectoryPath              string `json:"userHomeDirectoryPath,omitempty"`
	IsABEEnabled                       bool   `json:"isABEEnabled,omitempty"`
	IsScanForVirusesEnabled            bool   `json:"isScanForVirusesEnabled,omitempty"`
	IsFollowSymbolicLinks              bool   `json:"isFollowSymbolicLinks,omitempty"`
	IsFollowGlobalSymbolicLinks        bool   `json:"isFollowGlobalSymbolicLinks,omitempty"`
	IsForceFileNameToLowercase         bool   `json:"isForceFileNameToLowercase,omitempty"`
}

// CIFSShare represents an SMB/CIFS share (/storage/virtual-servers/{id}/cifs and /storage/filesystem-shares/cifs).
type CIFSShare struct {
	ObjectID        FlexID         `json:"objectId,omitempty"`
	ID              FlexID         `json:"id,omitempty"`
	ShareID         FlexID         `json:"shareId,omitempty"`
	Name            string         `json:"name,omitempty"`
	ShareName       string         `json:"shareName,omitempty"`
	Path            string         `json:"path,omitempty"`
	FilesystemPath  string         `json:"filesystemPath,omitempty"`
	FilesystemID    FlexID         `json:"filesystemId,omitempty"`
	FilesystemLabel string         `json:"filesystemLabel,omitempty"`
	EVSId           FlexID         `json:"evsId,omitempty"`
	VirtualServerID FlexID         `json:"virtualServerId,omitempty"`
	Comment         string         `json:"comment,omitempty"`
	CacheMode       string         `json:"cacheMode,omitempty"`
	CacheOption     string         `json:"cacheOption,omitempty"`
	AccessConfig    string         `json:"accessConfig,omitempty"`
	MaxUsers        int            `json:"maxUsers,omitempty"`
	ReadOnly        bool           `json:"readOnly,omitempty"`
	Status          string         `json:"status,omitempty"`
	Settings        *ShareSettings `json:"settings,omitempty"`
}

func (s CIFSShare) CanonicalID() string {
	return firstNonEmpty(s.ObjectID.String(), s.ShareID.String(), s.ID.String(), s.CanonicalName())
}
func (s CIFSShare) CanonicalName() string { return firstNonEmpty(s.Name, s.ShareName) }
func (s CIFSShare) CanonicalPath() string { return firstNonEmpty(s.Path, s.FilesystemPath) }
func (s CIFSShare) CanonicalEVS() string {
	return firstNonEmpty(s.VirtualServerID.String(), s.EVSId.String())
}
func (s CIFSShare) CanonicalFS() string {
	return firstNonEmpty(s.FilesystemLabel, s.FilesystemID.String())
}
func (s CIFSShare) CanonicalComment() string {
	if s.Settings != nil && s.Settings.Comment != "" {
		return s.Settings.Comment
	}
	return s.Comment
}
func (s CIFSShare) CanonicalCache() string {
	if s.Settings != nil && s.Settings.CacheOption != "" {
		return s.Settings.CacheOption
	}
	return firstNonEmpty(s.CacheOption, s.CacheMode)
}
func (s CIFSShare) CanonicalAccess() string {
	if s.Settings != nil && s.Settings.AccessConfig != "" {
		return s.Settings.AccessConfig
	}
	return s.AccessConfig
}
func (s CIFSShare) CanonicalMaxUsers() int {
	if s.Settings != nil && s.Settings.MaxConcurrentUsers != 0 {
		return s.Settings.MaxConcurrentUsers
	}
	return s.MaxUsers
}

// CIFSAuthentication represents an access control entry on a CIFS share (/storage/filesystem-shares/cifs/{id}/authentications).
type CIFSAuthentication struct {
	Name        string `json:"name,omitempty"`
	EncodedName string `json:"encodedName,omitempty"`
	Type        string `json:"type,omitempty"`
	Permission  string `json:"permission,omitempty"`
}

// NFSExport represents an NFS export (/storage/virtual-servers/{id}/nfs and /storage/filesystem-shares/nfs).
type NFSExport struct {
	ObjectID            FlexID         `json:"objectId,omitempty"`
	ID                  FlexID         `json:"id,omitempty"`
	ExportID            FlexID         `json:"exportId,omitempty"`
	Name                string         `json:"name,omitempty"`
	ExportName          string         `json:"exportName,omitempty"`
	Path                string         `json:"path,omitempty"`
	FilesystemPath      string         `json:"filesystemPath,omitempty"`
	ExportPath          string         `json:"exportPath,omitempty"`
	FilesystemID        FlexID         `json:"filesystemId,omitempty"`
	FilesystemLabel     string         `json:"filesystemLabel,omitempty"`
	EVSId               FlexID         `json:"evsId,omitempty"`
	VirtualServerID     FlexID         `json:"virtualServerId,omitempty"`
	AccessConfiguration string         `json:"accessConfiguration,omitempty"`
	AccessConfig        string         `json:"accessConfig,omitempty"`
	ReadOnly            bool           `json:"readOnly,omitempty"`
	Status              string         `json:"status,omitempty"`
	Settings            *ShareSettings `json:"settings,omitempty"`
}

func (e NFSExport) CanonicalID() string {
	return firstNonEmpty(e.ObjectID.String(), e.ExportID.String(), e.ID.String(), e.CanonicalName())
}
func (e NFSExport) CanonicalName() string { return firstNonEmpty(e.Name, e.ExportName) }
func (e NFSExport) CanonicalPath() string {
	return firstNonEmpty(e.Path, e.FilesystemPath, e.ExportPath)
}
func (e NFSExport) CanonicalEVS() string {
	return firstNonEmpty(e.VirtualServerID.String(), e.EVSId.String())
}
func (e NFSExport) CanonicalFS() string {
	return firstNonEmpty(e.FilesystemLabel, e.FilesystemID.String())
}
func (e NFSExport) CanonicalAccess() string {
	if e.Settings != nil && e.Settings.AccessConfig != "" {
		return e.Settings.AccessConfig
	}
	return firstNonEmpty(e.AccessConfig, e.AccessConfiguration)
}

// Snapshot represents a filesystem snapshot (/storage/filesystem-snapshots).
type Snapshot struct {
	ObjectID          FlexID    `json:"objectId,omitempty"`
	ID                FlexID    `json:"id,omitempty"`
	SnapshotID        FlexID    `json:"snapshotId,omitempty"`
	DisplayName       string    `json:"displayName,omitempty"`
	Name              string    `json:"name,omitempty"`
	SnapshotName      string    `json:"snapshotName,omitempty"`
	FilesystemID      FlexID    `json:"filesystemId,omitempty"`
	FilesystemLabel   string    `json:"filesystemLabel,omitempty"`
	AppSearchID       string    `json:"appSearchId,omitempty"`
	CreationTime      string    `json:"creationTime,omitempty"`
	CreatedAt         string    `json:"createdAt,omitempty"`
	ExpirationTime    string    `json:"expirationTime,omitempty"`
	RetentionInterval FlexInt64 `json:"retentionInterval,omitempty"`
	Status            string    `json:"status,omitempty"`
	Type              string    `json:"type,omitempty"`
	UsedBytes         FlexInt64 `json:"usedCapacity,omitempty"`
}

func (s Snapshot) CanonicalID() string {
	return firstNonEmpty(s.ObjectID.String(), s.SnapshotID.String(), s.ID.String(), s.CanonicalName())
}
func (s Snapshot) CanonicalName() string { return firstNonEmpty(s.DisplayName, s.Name, s.SnapshotName) }
func (s Snapshot) CanonicalFS() string {
	return firstNonEmpty(s.FilesystemLabel, s.FilesystemID.String())
}
func (s Snapshot) CanonicalTime() string { return firstNonEmpty(s.CreationTime, s.CreatedAt) }

// ObjectReplicationPolicy represents an object replication policy (/v9/storage/object-replication/policies).
type ObjectReplicationPolicy struct {
	ObjectID                    FlexID    `json:"objectId,omitempty"`
	PolicyID                    FlexID    `json:"policyId,omitempty"`
	Name                        string    `json:"name,omitempty"`
	SourceVirtualServerID       FlexID    `json:"sourceVirtualServerId,omitempty"`
	SourceIPAddress             string    `json:"sourceIpAddress,omitempty"`
	SourceFilesystemID          FlexID    `json:"sourceFilesystemId,omitempty"`
	SourceFilesystemLabel       string    `json:"sourceFilesystemLabel,omitempty"`
	SourceSnapshotRuleName      string    `json:"sourceSnapshotRuleName,omitempty"`
	DestinationIPAddress        string    `json:"destinationIpAddress,omitempty"`
	DestinationPort             FlexInt64 `json:"destinationPort,omitempty"`
	DestinationFilesystemLabel  string    `json:"destinationFilesystemLabel,omitempty"`
	DestinationSnapshotRuleName string    `json:"destinationSnapshotRuleName,omitempty"`
}

// ObjectReplicationSchedule represents an object replication schedule (/v9/storage/object-replication/schedules).
type ObjectReplicationSchedule struct {
	ObjectID       FlexID    `json:"objectId,omitempty"`
	ScheduleID     FlexID    `json:"scheduleId,omitempty"`
	PolicyID       FlexID    `json:"policyId,omitempty"`
	PolicyObjectID FlexID    `json:"policyObjectId,omitempty"`
	IntervalType   string    `json:"intervalType,omitempty"`
	Interval       FlexInt64 `json:"interval"`
	IntervalUnit   string    `json:"intervalUnit,omitempty"`
	IsEnabled      bool      `json:"isEnabled"`
	NextRunTime    FlexInt64 `json:"nextRunTime"`
	FinalRunTime   FlexInt64 `json:"finalRunTime"`
}

// ReplicationSnapshot is a replicated snapshot on a target filesystem.
type ReplicationSnapshot struct {
	Status             string    `json:"replicationSnapshotStatus,omitempty"`
	Type               string    `json:"replicationType,omitempty"`
	SourceFilesystemID FlexID    `json:"sourceFilesystemId,omitempty"`
	SourceSnapshotName string    `json:"sourceSnapshotName,omitempty"`
	SourceSnapshotTime FlexInt64 `json:"sourceSnapshotTime"`
	TargetFilesystemID FlexID    `json:"targetFilesystemId,omitempty"`
	TargetSnapshotName string    `json:"targetSnapshotName,omitempty"`
}

// ObjectReplicationReport describes one run of an object replication policy (/v9/storage/object-replication/policies/{id}/reports).
type ObjectReplicationReport struct {
	PolicyID                          FlexID    `json:"policyId,omitempty"`
	PolicyName                        string    `json:"policyName,omitempty"`
	PolicyTarget                      string    `json:"policyTarget,omitempty"`
	PolicyTargetFilesystemLabel       string    `json:"policyTargetFilesystemLabel,omitempty"`
	Status                            string    `json:"status,omitempty"`
	StartTime                         FlexInt64 `json:"startTime"`
	EndTime                           FlexInt64 `json:"endTime"`
	BytesTransferred                  FlexInt64 `json:"bytesTransferred"`
	BytesRemaining                    FlexInt64 `json:"bytesRemaining"`
	ObjectsTransferred                FlexInt64 `json:"objectsTransferred"`
	ObjectsRemaining                  FlexInt64 `json:"objectsRemaining"`
	SourceSnapshotName                string    `json:"sourceSnapshotName,omitempty"`
	SourceIncrementalBaseSnapshotName string    `json:"sourceIncrementalBaseSnapshotName,omitempty"`
	DestinationSnapshotName           string    `json:"destinationSnapshotName,omitempty"`
	ExtraStatusMessage                string    `json:"extraStatusMessage,omitempty"`
	Log                               string    `json:"log,omitempty"`
}

// VirtualVolume represents an HNAS virtual volume (V-VOL).
type VirtualVolume struct {
	ObjectID          FlexID   `json:"objectId,omitempty"`
	ID                FlexID   `json:"id,omitempty"`
	VirtualVolumeID   FlexID   `json:"virtualVolumeId,omitempty"`
	Name              string   `json:"name,omitempty"`
	VirtualVolumeName string   `json:"virtualVolumeName,omitempty"`
	Path              string   `json:"path,omitempty"`
	FilesystemPath    string   `json:"filesystemPath,omitempty"`
	FilesystemID      FlexID   `json:"filesystemId,omitempty"`
	FilesystemLabel   string   `json:"filesystemLabel,omitempty"`
	EVSId             FlexID   `json:"evsId,omitempty"`
	VirtualServerID   FlexID   `json:"virtualServerId,omitempty"`
	Emails            []string `json:"emails,omitempty"`
	Status            string   `json:"status,omitempty"`
	QuotaEnabled      bool     `json:"quotaEnabled,omitempty"`

	// HNAS sends these as strings. Nil means it did not send them.
	FileCount           *FlexInt64 `json:"fileCount,omitempty"`
	TotalVolumeCapacity *FlexInt64 `json:"totalVolumeCapacity,omitempty"`
	UsageVolumeCapacity *FlexInt64 `json:"usageVolumeCapacity,omitempty"`
}

func (v VirtualVolume) CanonicalID() string {
	return firstNonEmpty(v.ObjectID.String(), v.VirtualVolumeID.String(), v.ID.String(), v.CanonicalName())
}
func (v VirtualVolume) CanonicalName() string { return firstNonEmpty(v.Name, v.VirtualVolumeName) }
func (v VirtualVolume) CanonicalPath() string { return firstNonEmpty(v.Path, v.FilesystemPath) }
func (v VirtualVolume) CanonicalFS() string {
	return firstNonEmpty(v.FilesystemLabel, v.FilesystemID.String())
}
func (v VirtualVolume) CanonicalEVS() string {
	return firstNonEmpty(v.VirtualServerID.String(), v.EVSId.String())
}

// QuotaThreshold represents diskUsageThreshold / fileCountThreshold in HNAS v8/v9 quotas.
type QuotaThreshold struct {
	Limit   FlexInt64 `json:"limit,omitempty"`
	IsHard  bool      `json:"isHard,omitempty"`
	Warning int       `json:"warning,omitempty"`
	Severe  int       `json:"severe,omitempty"`
	Reset   int       `json:"reset,omitempty"`
}

// QuotaDetails captures nested "quota" object in HNAS v8/v9 quota responses.
type QuotaDetails struct {
	LogEvent           bool            `json:"logEvent,omitempty"`
	DiskUsageThreshold *QuotaThreshold `json:"diskUsageThreshold,omitempty"`
	FileCountThreshold *QuotaThreshold `json:"fileCountThreshold,omitempty"`
	DiskUsage          FlexInt64       `json:"diskUsage,omitempty"`
	FileCount          FlexInt64       `json:"fileCount,omitempty"`
}

// Quota represents a filesystem or virtual volume quota.
type Quota struct {
	ObjectID        FlexID        `json:"objectId,omitempty"`
	QuotaObjectID   FlexID        `json:"quotaObjectId,omitempty"`
	ID              FlexID        `json:"id,omitempty"`
	QuotaID         FlexID        `json:"quotaId,omitempty"`
	Type            string        `json:"type,omitempty"`
	TargetType      string        `json:"targetType,omitempty"`
	Target          string        `json:"target,omitempty"`
	TargetName      string        `json:"targetName,omitempty"`
	FilesystemID    FlexID        `json:"filesystemId,omitempty"`
	VirtualVolumeID FlexID        `json:"virtualVolumeId,omitempty"`
	UsageBytes      FlexInt64     `json:"usage,omitempty"`
	UsedBytes       FlexInt64     `json:"usedCapacity,omitempty"`
	LimitBytes      FlexInt64     `json:"limit,omitempty"`
	HardLimitBytes  FlexInt64     `json:"hardLimit,omitempty"`
	WarningBytes    FlexInt64     `json:"warningThreshold,omitempty"`
	SoftLimitBytes  FlexInt64     `json:"softLimit,omitempty"`
	Status          string        `json:"status,omitempty"`
	Quota           *QuotaDetails `json:"quota,omitempty"`
}

func (q Quota) CanonicalID() string {
	return firstNonEmpty(q.ObjectID.String(), q.QuotaObjectID.String(), q.QuotaID.String(), q.ID.String())
}
func (q Quota) CanonicalType() string { return firstNonEmpty(q.TargetType, q.Type) }
func (q Quota) CanonicalTarget() string {
	return firstNonEmpty(q.TargetName, q.Target, q.VirtualVolumeID.String())
}
func (q Quota) CanonicalUsed() int64 {
	if q.Quota != nil && q.Quota.DiskUsage > 0 {
		return int64(q.Quota.DiskUsage)
	}
	if q.UsageBytes > 0 {
		return int64(q.UsageBytes)
	}
	return int64(q.UsedBytes)
}
func (q Quota) CanonicalLimit() int64 {
	if q.Quota != nil && q.Quota.DiskUsageThreshold != nil && q.Quota.DiskUsageThreshold.Limit > 0 {
		return int64(q.Quota.DiskUsageThreshold.Limit)
	}
	if q.LimitBytes > 0 {
		return int64(q.LimitBytes)
	}
	return int64(q.HardLimitBytes)
}

// SystemDrive represents a backend system drive / LUN (/storage/system-drives).
type SystemDrive struct {
	ObjectID                FlexID    `json:"objectId,omitempty"`
	ID                      FlexID    `json:"id,omitempty"`
	SystemDriveID           FlexID    `json:"systemDriveId,omitempty"`
	Label                   string    `json:"label,omitempty"`
	Name                    string    `json:"name,omitempty"`
	Status                  string    `json:"status,omitempty"`
	SpanID                  FlexID    `json:"spanId,omitempty"`
	StoragePoolID           FlexID    `json:"storagePoolId,omitempty"`
	SpanLabel               string    `json:"spanLabel,omitempty"`
	CapacityBytes           FlexInt64 `json:"capacity,omitempty"`
	Tier                    string    `json:"tier,omitempty"`
	Vendor                  string    `json:"vendor,omitempty"`
	Model                   string    `json:"model,omitempty"`
	SerialNumber            string    `json:"serialNumber,omitempty"`
	IsAssignedToStoragePool *bool     `json:"isAssignedToStoragePool,omitempty"`
	IsAccessAllowed         *bool     `json:"isAccessAllowed,omitempty"`
}

func (d SystemDrive) CanonicalID() string {
	return firstNonEmpty(d.SystemDriveID.String(), d.ObjectID.String(), d.ID.String())
}
func (d SystemDrive) CanonicalName() string { return firstNonEmpty(d.Label, d.Name) }
func (d SystemDrive) CanonicalPool() string {
	return firstNonEmpty(d.SpanLabel, d.StoragePoolID.String(), d.SpanID.String())
}

// FileDevice represents top-level HNAS cluster/device info (/storage/file-devices).
type FileDevice struct {
	ObjectID        FlexID `json:"objectId,omitempty"`
	Name            string `json:"name,omitempty"`
	Model           string `json:"model,omitempty"`
	FirmwareVersion string `json:"firmwareVersion,omitempty"`
	SerialNumber    string `json:"serialNumber,omitempty"`
	ClusterName     string `json:"clusterName,omitempty"`
	Status          string `json:"status,omitempty"`
}

// EthernetInterface represents a network or aggregate port (/storage/file-devices/ethernet-interfaces).
type EthernetInterface struct {
	Name                     string `json:"name,omitempty"`
	Type                     string `json:"type,omitempty"`
	Status                   string `json:"status,omitempty"`
	LinkStatus               string `json:"linkStatus,omitempty"`
	Speed                    string `json:"speed,omitempty"`
	MTU                      int    `json:"mtu,omitempty"`
	IsAggregationAllowed     bool   `json:"isAggregationAllowed,omitempty"`
	IsVirtualServerIPAllowed bool   `json:"isVirtualServerIpAllowed,omitempty"`
}

// NTPServer represents an NTP server entry (/storage/file-devices/ntp-servers).
type NTPServer struct {
	Address string `json:"address,omitempty"`
	Server  string `json:"server,omitempty"`
	Host    string `json:"host,omitempty"`
	Status  string `json:"status,omitempty"`
}

func (n NTPServer) CanonicalAddress() string {
	return firstNonEmpty(n.Address, n.Server, n.Host)
}

// JobStatus represents an async HNAS REST job/task response (HTTP 202).
type JobStatus struct {
	JobID       FlexID `json:"jobId,omitempty"`
	ID          FlexID `json:"id,omitempty"`
	Status      string `json:"status,omitempty"`
	State       string `json:"state,omitempty"`
	Progress    int    `json:"progress,omitempty"`
	Message     string `json:"message,omitempty"`
	ResourceURI string `json:"resourceUri,omitempty"`
	Error       string `json:"error,omitempty"`
}

func (j JobStatus) CanonicalID() string     { return firstNonEmpty(j.JobID.String(), j.ID.String()) }
func (j JobStatus) CanonicalStatus() string { return strings.ToUpper(firstNonEmpty(j.Status, j.State)) }

// ClusterSummary aggregates concurrently fetched inventory for the status dashboard.
type ClusterSummary struct {
	Nodes          []Node          `json:"nodes"`
	VirtualServers []VirtualServer `json:"virtualServers"`
	StoragePools   []StoragePool   `json:"storagePools"`
	Filesystems    []Filesystem    `json:"filesystems"`
	SystemDrives   []SystemDrive   `json:"systemDrives"`
	Warnings       []string        `json:"warnings,omitempty"`
	ElapsedMs      int64           `json:"elapsedMs"`
}
