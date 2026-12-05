package plugins

import "testing"

func TestRepository(t *testing.T) {
	for _, v := range []string{"", "http://host/repo", "https://host", "https://user:token@host/repo", "https://host/repo?secret=a", "https://host/repo#token", "https://host:99999/repo", "https://host/%2e%2e", "https://host/repo%0a", "https://host/repo%3ftoken=x"} {
		if ValidRepository(v) {
			t.Errorf("accepted %q", v)
		}
	}
	if !ValidRepository("https://git.internal:8443/group/subgroup/plugin.git") {
		t.Fatal("private repository rejected")
	}
}

func TestPluginPolicy(t *testing.T) {
	c := Configuration{Scope: "tenant", Settings: Defaults()}
	if err := c.Validate("", 1024); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*Configuration){
		func(c *Configuration) { c.Team = "other" },
		func(c *Configuration) { c.Scope = "team" },
		func(c *Configuration) { c.Settings.Calls = 1 },
		func(c *Configuration) { c.Settings.TimeoutMS = 0 },
		func(c *Configuration) { c.Settings.Bytes = 17 << 20 },
		func(c *Configuration) { c.Settings.MemoryMiB = 63 },
		func(c *Configuration) { c.Settings.AcceptSharedState = true },
	} {
		bad := c
		edit(&bad)
		if bad.Validate("", 1024) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	c.Settings.Mode = "pooled"
	c.Settings.AcceptSharedState = true
	c.Settings.Pool = &Pool{Instances: 1, IdleSeconds: 60, LifetimeSeconds: 1800, Uses: 10000}
	if c.Validate("", 1) == nil || c.Validate("go-stateless-c0", 1) != nil {
		t.Fatal("pooled profile check")
	}
	c.Settings.Pool.Waiting = -1
	if c.Validate("go-stateless-c0", 1) == nil {
		t.Fatal("negative queue accepted")
	}
}
