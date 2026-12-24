package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/huangdijia/hyperf-go/src/config"
)

const deploymentProfile = `{"hf_deployment":{"termination_grace":"30s","drain_delay":"2s","secret_files":["redis.password"]}}`

func TestM18MountedSecrets(t *testing.T) {
	cfgDir, secretDir := t.TempDir(), t.TempDir()
	putProfile(t, cfgDir, "app", "{}")
	putProfile(t, cfgDir, "production", deploymentProfile)
	defaults := map[string]any{"redis": map[string]any{"password": ""}}
	env := map[string]string{"HF_SECRETS_DIR": secretDir}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	load := func() (map[string]any, error) { return config.LoadProfile(defaults, cfgDir, "production", lookup) }
	path := filepath.Join(secretDir, "redis.password")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const marker = "private-value"
	reject := func() {
		t.Helper()
		v, err := load()
		if v != nil || err == nil || strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), secretDir) {
			t.Fatal("expected safe error and no partial config")
		}
	}
	reject()
	for _, txt := range []string{"", "\r\n", " ", marker + "\n\n", marker + "\x00", marker + "\xff", strings.Repeat("x", 65537)} {
		write(txt)
		reject()
	}
	write(marker + " \r\n")
	v, err := load()
	if err != nil || config.New(v).Get("redis.password", nil) != marker+" " || config.New(defaults).Get("redis.password", nil) != "" {
		t.Fatal("load or isolation")
	}
	write("next")
	changed, err := load()
	if err != nil || config.New(changed).Get("redis.password", nil) != "next" || config.New(v).Get("redis.password", nil) != marker+" " {
		t.Fatal("rotation")
	}
	for _, txt := range []string{"", marker} {
		env["HF_CFG__REDIS__PASSWORD"] = txt
		reject()
	}
	delete(env, "HF_CFG__REDIS__PASSWORD")
	for _, key := range []string{"redis.password\",\"redis.password", "unavailable", "../redis.password", "redis", "redis.missing", "hf_deployment.drain_delay"} {
		putProfile(t, cfgDir, "production", strings.Replace(deploymentProfile, "redis.password", key, 1))
		reject()
	}
	putProfile(t, cfgDir, "production", deploymentProfile)
	env["HF_SECRETS_DIR"] = "./private-value"
	reject()
	env["HF_SECRETS_DIR"] = secretDir
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(cfgDir, "app.json"), path); err == nil {
		reject()
		if err = os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(secretDir, "current"), []byte(marker), 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.Symlink("current", path); err != nil {
			t.Fatal(err)
		}
		got, err := load()
		if err != nil || config.New(got).Get("redis.password", nil) != marker {
			t.Fatal("projected volume")
		}
	}
	t.Log("mounted secret isolation, rotation on reload, conflicts, path confinement and redacted errors verified")
}

func TestM18DeploymentBudget(t *testing.T) {
	r := config.New(map[string]any{"hf_deployment": map[string]any{"termination_grace": "30s", "drain_delay": "2s"}})
	runtime, err := config.LoadRuntime(r, nil)
	delay, err2 := r.DrainDelay(runtime.ShutdownGrace)
	if err != nil || err2 != nil || delay != 2*time.Second {
		t.Fatal(err, err2)
	}
	_, err = config.LoadRuntime(r, func(k string) (string, bool) { return "14s", k == "HF_SHUTDOWN_GRACE" })
	if err == nil {
		t.Fatal("runtime override exceeded budget")
	}
	for _, tc := range [][2]string{{"2s", "bad"}, {"-1s", "20s"}, {"0s", "3s"}, {"1s", "4s"}, {"2562047h", "2562047h47m16.854775807s"}} {
		r.Set("hf_deployment.drain_delay", tc[0])
		r.Set("hf_deployment.termination_grace", tc[1])
		if _, err = r.DrainDelay(time.Hour); err == nil {
			t.Fatal(tc)
		}
	}
	t.Log("shutdown budget includes drain delay, effective grace and positive cleanup margin")
}
