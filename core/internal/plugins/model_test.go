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
	if err := c.Validate("go-stateless-c0", 1024); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*Configuration){
		func(c *Configuration) { c.Team = "other" },
		func(c *Configuration) { c.Scope = "team" },
		func(c *Configuration) { c.Settings.Calls = 1 },
		func(c *Configuration) { c.Settings.TimeoutMS = 0 },
		func(c *Configuration) { c.Settings.Bytes = 17 << 20 },
		func(c *Configuration) { c.Settings.MemoryMiB = 63 },
		func(c *Configuration) { c.Settings.Pool.MinIdle = new(-1) },
		func(c *Configuration) { c.Settings.Pool.MinIdle = new(4097) },
		func(c *Configuration) { c.Settings.Pool.RetainMiB = 63 },
		func(c *Configuration) { c.Settings.Pool.RetainMiB = 65 },
		func(c *Configuration) { c.Settings.Pool.Uses = 0 },
		func(c *Configuration) { c.Settings.Pool.LifetimeSeconds = 30 },
		func(c *Configuration) { c.Settings.Pool = Pool{} },
	} {
		bad := c
		edit(&bad)
		if bad.Validate("go-stateless-c0", 1024) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	c.Settings.Pool.MinIdle = new(0)
	if c.Validate("", 1) == nil || c.Validate("go-stateless-c0", 1) != nil {
		t.Fatal("checked profile required")
	}
}
