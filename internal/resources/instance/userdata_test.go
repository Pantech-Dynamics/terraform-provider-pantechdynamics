package instance

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

func TestUserDataProblem(t *testing.T) {
	secret := "#cloud-config\nwrite_files: [{path: /etc/token, content: hunter2-secret}]\n"
	tests := []struct {
		name, in string
		ok       bool
	}{
		{"cloud-config", secret, true},
		{"script", "#!/bin/bash\necho hi\n", true},
		{"boothook", "#cloud-boothook\necho hi", true},
		{"jinja", "## template: jinja\n#cloud-config\n", true},
		{"multipart", "Content-Type: multipart/mixed; boundary=x\n", true},
		{"base64", "I2Nsb3VkLWNvbmZpZw==", false},
		{"include", "#include\nhttps://example.com/a", false},
		{"empty prefix", "packages: [nginx]", false},
		{"not utf-8", "#!/bin/sh\n\xff\xfe", false},
		{"exactly 10 KiB", "#!/bin/sh\n" + strings.Repeat("a", maxUserDataBytes-10), true},
		{"one byte over", "#!/bin/sh\n" + strings.Repeat("a", maxUserDataBytes-9) + "hunter2-secret", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := userDataProblem(tt.in)
			if (p == "") != tt.ok {
				t.Fatalf("problem = %q, want ok = %v", p, tt.ok)
			}
			if strings.Contains(p, "hunter2") {
				t.Fatal("a diagnostic must never quote user_data: it may hold secrets")
			}
		})
	}
}

func TestAdminAccessProblem(t *testing.T) {
	for in, ok := range map[string]bool{
		"203.0.113.7": true, "203.0.113.0/24": true, "198.51.0.0/16": true,
		"198.0.0.0/8": false, "10.1.2.3": false, "192.168.1.0/24": false, "127.0.0.1": false, "100.64.1.1": false,
		"169.254.169.254": false, "2001:db8::1": false, "not-an-ip": false, "0.0.0.0/0": false,
	} {
		if got := adminAccessProblem(in) == ""; got != ok {
			t.Errorf("%s: ok = %v, want %v (%s)", in, got, ok, adminAccessProblem(in))
		}
	}
}

func TestStateImageID(t *testing.T) {
	custom := &client.Instance{ImageID: "img_ubuntu", CustomImageID: ptr("cimg_1")}
	plain := &client.Instance{ImageID: "img_ubuntu"}
	tests := []struct {
		name string
		prev types.String
		inst *client.Instance
		want string
	}{
		{"configured custom image kept", types.StringValue("cimg_1"), custom, "cimg_1"},
		{"configured catalogue id kept", types.StringValue("img_ubuntu"), plain, "img_ubuntu"},
		{"unset reads the catalogue id", types.StringNull(), custom, "img_ubuntu"},
		{"unknown reads the catalogue id", types.StringUnknown(), plain, "img_ubuntu"},
		{"changed outside Terraform shows drift", types.StringValue("cimg_2"), custom, "img_ubuntu"},
	}
	for _, tt := range tests {
		if got := stateImageID(tt.prev, tt.inst).ValueString(); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestUserDataAfterRead(t *testing.T) {
	ud := types.StringValue("#!/bin/sh\n")
	if got := userDataAfterRead(ud, &client.Instance{UserDataPresent: true}); !got.Equal(ud) {
		t.Errorf("present: got %v, want the configured value kept", got)
	}
	if got := userDataAfterRead(ud, &client.Instance{UserDataPresent: false}); !got.IsNull() {
		t.Errorf("rebuilt without user data: got %v, want null so the next plan replaces", got)
	}
	if got := userDataAfterRead(types.StringNull(), &client.Instance{UserDataPresent: true}); !got.IsNull() {
		t.Errorf("not configured: got %v, want null", got)
	}
}

func TestAppSlugAndEmailValidators(t *testing.T) {
	for s, ok := range map[string]bool{"wordpress": true, "ghost-5": true, "WordPress": false, "../etc": false, "": false} {
		if appSlugPattern.MatchString(s) != ok {
			t.Errorf("slug %q: want ok = %v", s, ok)
		}
	}
	for s, ok := range map[string]bool{"ops@example.com": true, "a.b+c@sub.example.org": true, "no-at.example.com": false, "a@b": false, "x@exa mple.com": false, "<script>@x.com": false} {
		if emailPattern.MatchString(s) != ok {
			t.Errorf("email %q: want ok = %v", s, ok)
		}
	}
}
