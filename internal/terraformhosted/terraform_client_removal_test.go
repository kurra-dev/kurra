package terraformhosted_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// dropInstall removes what init installed but keeps the lock file, so the next
// init resolves the pinned release again from the registry.
func (c *client) dropInstall() {
	_ = os.RemoveAll(filepath.Join(c.dir, ".terraform"))
}

// Terraform and OpenTofu install a pinned hosted module. After an
// administrator removes the version a fresh init cannot find it, after a
// restore it installs again, and after a purge it is gone for good: the
// version is never accepted again and the content is deleted. Each client
// works on a module of its own, so one client's purge does not end the other's
// run.
func TestClient_RemovedModuleCannotBeInstalled(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		hostport, ca := tlsRegistry(t, e)

		eachClient(t, func(t *testing.T, name, image, entrypoint string) {
			module := "vpc-" + name
			archive := buildArchive(t, []tarEntry{{name: "main.tf", body: "output \"hello\" { value = \"from kurra\" }\n"}})
			e.mustUploadModule(t, "kurra", module, "aws", "1.0.0", archive)
			body := adminBody{"namespace": "kurra", "name": module, "system": "aws", "version": "1.0.0"}
			admin := func(action string, want int) {
				t.Helper()
				requireStatus(t, e.adminCallAt(e.adminPath(e.hosted.ID, "terraform-modules", action), tokenAdmin, body), want)
			}

			c := newClient(t, image, entrypoint, hostport, ca, tokenOwner)
			c.write("main.tf", fmt.Sprintf("module \"m\" {\n  source  = %q\n  version = \"1.0.0\"\n}\n", hostport+"/kurra/"+module+"/aws"))
			install := func(want bool, step string) {
				t.Helper()
				c.reset()
				out, err := c.run("init", "-no-color")
				installed := c.exists(".terraform/modules/m/main.tf")
				if want && (err != nil || !installed) {
					t.Fatalf("%s init %s: %v\n%s", name, step, err, out)
				}
				if !want && (err == nil || installed) {
					t.Fatalf("%s init %s succeeded (installed %v):\n%s", name, step, installed, out)
				}
				t.Logf("%s init %s: err = %v", name, step, err)
			}

			install(true, "before the removal")
			admin("remove", http.StatusOK)
			install(false, "after the removal")
			admin("restore", http.StatusOK)
			install(true, "after the restore")
			admin("remove", http.StatusOK)
			admin("purge", http.StatusOK)
			install(false, "after the purge")
			admin("restore", http.StatusConflict)
			requireStatus(t, e.uploadModule(t, e.hosted.ID, "kurra", module, "aws", "1.0.0", archive), http.StatusConflict)
			install(false, "after a refused re-upload")
		})
	})
}

// A lock file pins a hosted provider's release. Terraform and OpenTofu cannot
// install it once an administrator removes the version, install it again after
// a restore, and cannot after a purge.
func TestClient_RemovedProviderCannotBeInstalled(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		s := newSigner(t, "release")
		e.registerKey(t, e.hosted.ID, s)
		hostport, ca := tlsRegistry(t, e)

		eachClient(t, func(t *testing.T, name, image, entrypoint string) {
			typ := "random" + name
			e.mustUploadProvider(t, "kurra", realRelease(t, s, typ, "1.0.0", "linux_amd64", "linux_arm64"), "5.0")
			body := adminBody{"namespace": "kurra", "type": typ, "version": "1.0.0"}
			admin := func(action string, want int) {
				t.Helper()
				requireStatus(t, e.adminCallAt(e.adminPath(e.hosted.ID, "terraform-providers", action), tokenAdmin, body), want)
			}

			c := newClient(t, image, entrypoint, hostport, ca, tokenOwner)
			c.write("main.tf", fmt.Sprintf("terraform {\n  required_providers {\n    random = {\n      source  = %q\n      version = \"1.0.0\"\n    }\n  }\n}\n", hostport+"/kurra/"+typ))
			c.reset()
			if out, err := c.run("init", "-no-color"); err != nil || !c.exists(".terraform.lock.hcl") {
				t.Fatalf("%s first init: %v\n%s", name, err, out)
			}
			install := func(want bool, step string) {
				t.Helper()
				c.dropInstall()
				out, err := c.run("init", "-no-color")
				if want && err != nil {
					t.Fatalf("%s init %s: %v\n%s", name, step, err, out)
				}
				if !want && err == nil {
					t.Fatalf("%s init %s succeeded:\n%s", name, step, out)
				}
				t.Logf("%s init %s: err = %v", name, step, err)
			}

			install(true, "with the lock file, before the removal")
			admin("remove", http.StatusOK)
			install(false, "after the removal")
			admin("restore", http.StatusOK)
			install(true, "after the restore")
			admin("remove", http.StatusOK)
			admin("purge", http.StatusOK)
			install(false, "after the purge")
			admin("restore", http.StatusConflict)
		})
	})
}
