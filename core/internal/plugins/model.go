// Package plugins holds publication metadata. It has no WASM runtime dependency.
package plugins

import (
	"errors"

	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bishoku/vmcp/core/internal/toolschema"
)

type Actor struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Issuer string `json:"issuer,omitempty"`
}

type Pool struct {
	// Nil inherits the gateway default. An explicit zero keeps no warm floor.
	MinIdle         *int `json:"minIdle,omitempty"`
	RetainMiB       int  `json:"retainMiB"`
	IdleSeconds     int  `json:"idleSeconds"`
	LifetimeSeconds int  `json:"lifetimeSeconds"`
	Uses            int  `json:"uses"`
}

type Settings struct {
	MemoryMiB int  `json:"memoryMiB"`
	Calls     int  `json:"calls"`
	Parallel  int  `json:"parallel"`
	TimeoutMS int  `json:"timeoutMs"`
	Bytes     int  `json:"bytes"`
	Pool      Pool `json:"pool"`
}

type Configuration struct {
	Scope    string   `json:"scope"`
	Team     string   `json:"team,omitempty"`
	Enabled  bool     `json:"enabled"`
	Settings Settings `json:"settings"`
}

// Option exposes only the immutable information needed by an upstream editor.
type Option struct {
	ID      string                  `json:"id"`
	Name    string                  `json:"name"`
	Version string                  `json:"version"`
	Digest  string                  `json:"sha256"`
	Tools   []toolschema.PluginTool `json:"tools"`
}

type Version struct {
	Tools            []toolschema.PluginTool `json:"tools"`
	BindingEligible  bool                    `json:"bindingEligible"`
	ID               string                  `json:"id"`
	Name             string                  `json:"name"`
	Version          string                  `json:"version"`
	Repository       string                  `json:"repository"`
	Digest           string                  `json:"sha256"`
	ABI              string                  `json:"abi"`
	Dependencies     []string                `json:"dependencies"`
	SourceCheck      string                  `json:"sourceCheck,omitempty"`
	MinPages         uint32                  `json:"minPages"`
	UploadedBy       Actor                   `json:"uploadedBy"`
	UploadedAt       time.Time               `json:"uploadedAt"`
	Revision         int64                   `json:"revision"`
	SettingsRevision int64                   `json:"settingsRevision"`
	Configuration
}

func Defaults() Settings {
	return Settings{Pool: Pool{IdleSeconds: 60, LifetimeSeconds: 1800, Uses: 10000}, MemoryMiB: 64, Calls: 4, Parallel: 2, TimeoutMS: 2000, Bytes: 1 << 20}
}

func (c Configuration) Validate(profile string, minPages uint32) error {
	if !(c.Scope == "tenant" && c.Team == "" || c.Scope == "team" && c.Team != "") {
		return errors.New("select tenant scope or specify a team for team scope")
	}
	s := c.Settings
	if s.MemoryMiB < 1 || s.MemoryMiB > 256 || uint32(s.MemoryMiB*16) < minPages ||
		s.Calls < 1 || s.Calls > 64 || s.Parallel < 1 || s.Parallel > s.Calls ||
		s.TimeoutMS < 1 || s.TimeoutMS > 60000 || s.Bytes < 1 || s.Bytes > 16<<20 {
		return errors.New("invalid execution limits or insufficient memory for this module")
	}
	if profile != "go-stateless-c0" {
		return errors.New("rebuild the plugin with vmcp-tools build")
	}
	p := s.Pool
	if p.MinIdle != nil && (*p.MinIdle < 0 || *p.MinIdle > 4096) {
		return errors.New("minIdle must be between 0 and 4096 or omitted to inherit the gateway default")
	}
	if p.RetainMiB < 0 || p.RetainMiB > s.MemoryMiB || (p.RetainMiB > 0 && uint32(p.RetainMiB*16) < minPages) {
		return errors.New("retainMiB must be zero or between the module minimum and the instance memory limit")
	}
	if p.Uses < 1 || int64(p.Uses) > 9007199254740991 || p.IdleSeconds < 1 || p.LifetimeSeconds < p.IdleSeconds || int64(p.LifetimeSeconds) > int64(time.Duration(1<<63-1)/time.Second) {
		return errors.New("invalid pool limits")
	}
	return nil
}

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)

func ValidIdentifier(v string) bool { return identifier.MatchString(v) }
func ValidRepository(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#\\ \t\r\n") || u.RawPath != "" {
		return false
	}
	if strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return false
		}
	}
	path := strings.Trim(u.Path, "/")
	if path == "" {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == "." || part == ".." || part == "" || strings.ContainsAny(part, "@:\\?#\x00\r\n\t") {
			return false
		}
	}
	return true
}

type Change struct {
	Revision      int64     `json:"revision"`
	ChangedAt     time.Time `json:"changedAt"`
	Actor         Actor     `json:"actor"`
	Configuration struct {
		TeamID           string   `json:"teamId,omitempty"`
		Scope            string   `json:"scope"`
		Enabled          bool     `json:"enabled"`
		Settings         Settings `json:"settings"`
		SettingsRevision int64    `json:"settingsRevision"`
	} `json:"configuration"`
}
