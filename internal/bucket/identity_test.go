package bucket

import (
	"errors"
	"testing"
)

func TestIdentity(t *testing.T) {
	tests := []struct {
		name     string
		authMode AuthMode
		endpoint string
		bucket   string
		want     string
	}{
		{"no endpoint is AWS", AuthModeAssumeRole, "", "data", "aws/data"},
		{"a GCS bucket is GCS's global namespace", AuthModeGCPServiceAccount, "", "data", "gcs/data"},
		{"AWS bucket reached with static keys is AWS too", AuthModeStatic, "", "data", "aws/data"},
		{"the global S3 endpoint", AuthModeStatic, "https://s3.amazonaws.com", "data", "aws/data"},
		{"a regional S3 endpoint", AuthModeStatic, "https://s3.eu-west-2.amazonaws.com", "data", "aws/data"},
		{"another region's endpoint", AuthModeStatic, "https://s3.ap-southeast-2.amazonaws.com", "data", "aws/data"},
		{"a dual-stack endpoint", AuthModeStatic, "https://s3.dualstack.us-east-1.amazonaws.com", "data", "aws/data"},
		{"a virtual-hosted endpoint", AuthModeStatic, "https://data.s3.us-west-2.amazonaws.com", "data", "aws/data"},
		{"a China region endpoint is not AWS's global namespace", AuthModeStatic, "https://s3.cn-north-1.amazonaws.com.cn", "data", "s3.cn-north-1.amazonaws.com.cn/data"},
		{"AWS host case is ignored", AuthModeStatic, "https://S3.US-EAST-1.AmazonAWS.com", "data", "aws/data"},
		{"AWS trailing dot", AuthModeStatic, "https://s3.us-east-1.amazonaws.com.", "data", "aws/data"},
		{"a host that only ends in amazonaws.com text", AuthModeStatic, "https://notamazonaws.com", "data", "notamazonaws.com/data"},
		{"a self-hosted host", AuthModeStatic, "http://rustfs:9000", "data", "rustfs:9000/data"},
		{"host case is ignored", AuthModeStatic, "http://RustFS.Example.COM:9000", "data", "rustfs.example.com:9000/data"},
		{"a trailing dot is ignored", AuthModeStatic, "http://rustfs.example.com.:9000", "data", "rustfs.example.com:9000/data"},
		{"the default https port is dropped", AuthModeStatic, "https://storage.example.com:443", "data", "storage.example.com/data"},
		{"the default http port is dropped", AuthModeStatic, "http://storage.example.com:80", "data", "storage.example.com/data"},
		{"no port equals the default port", AuthModeStatic, "https://storage.example.com", "data", "storage.example.com/data"},
		{"a non-default port is kept", AuthModeStatic, "https://storage.example.com:8443", "data", "storage.example.com:8443/data"},
		{"port 443 on http is not the default", AuthModeStatic, "http://storage.example.com:443", "data", "storage.example.com:443/data"},
		{"port 80 on https is not the default", AuthModeStatic, "https://storage.example.com:80", "data", "storage.example.com:80/data"},
		{"the path of the endpoint is not part of the identity", AuthModeStatic, "https://storage.example.com/s3/", "data", "storage.example.com/data"},
		{"an IPv6 literal", AuthModeStatic, "http://[::1]:9000", "data", "[::1]:9000/data"},
		{"an endpoint without a scheme falls back to the trimmed text", AuthModeStatic, "  Storage.Example.com:9000 ", "data", "storage.example.com:9000/data"},
		{"the bucket name is case-sensitive", AuthModeStatic, "http://rustfs:9000", "Data", "rustfs:9000/Data"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Identity(tt.authMode, tt.endpoint, tt.bucket); got != tt.want {
				t.Fatalf("Identity(%q, %q, %q) = %q, want %q", tt.authMode, tt.endpoint, tt.bucket, got, tt.want)
			}
		})
	}
}

func TestIdentity_SameBucketReachedDifferentWays(t *testing.T) {
	same := [][2]string{
		{"", "https://s3.eu-west-1.amazonaws.com"},
		{"https://s3.us-east-1.amazonaws.com", "https://s3.eu-west-1.amazonaws.com"},
		{"http://Rustfs:9000", "http://rustfs.:9000"},
		{"https://storage.example.com", "https://storage.example.com:443"},
	}
	for _, p := range same {
		if a, b := Identity(AuthModeStatic, p[0], "x"), Identity(AuthModeStatic, p[1], "x"); a != b {
			t.Errorf("%q and %q should be the same bucket: %q != %q", p[0], p[1], a, b)
		}
	}
	different := [][2]string{
		{"http://rustfs:9000", "http://rustfs:9001"},
		{"http://rustfs:9000", "http://other:9000"},
		{"", "http://rustfs:9000"},
		{"https://storage.example.com", "https://storage.example.com:8443"},
	}
	for _, p := range different {
		if a, b := Identity(AuthModeStatic, p[0], "x"), Identity(AuthModeStatic, p[1], "x"); a == b {
			t.Errorf("%q and %q should be different buckets, both are %q", p[0], p[1], a)
		}
	}
	if Identity(AuthModeStatic, "", "a") == Identity(AuthModeStatic, "", "b") {
		t.Error("different bucket names must be different buckets")
	}
}

func TestCheckNotShared(t *testing.T) {
	others := []Bucket{
		{TenantID: "t2", AuthMode: AuthModeAssumeRole, Name: "aws-data"},
		{TenantID: "t3", AuthMode: AuthModeStatic, Endpoint: "http://rustfs:9000", Name: "local-data"},
	}
	tests := []struct {
		name     string
		tenant   string
		authMode AuthMode
		endpoint string
		bucket   string
		wantErr  bool
	}{
		{"an unused bucket", "t1", AuthModeAssumeRole, "", "mine", false},
		{"another tenant's AWS bucket", "t1", AuthModeAssumeRole, "", "aws-data", true},
		{"another tenant's AWS bucket through a regional endpoint", "t1", AuthModeStatic, "https://s3.eu-west-2.amazonaws.com", "aws-data", true},
		{"another tenant's self-hosted bucket", "t1", AuthModeStatic, "http://rustfs:9000", "local-data", true},
		{"another tenant's self-hosted bucket, host in other case", "t1", AuthModeStatic, "http://RUSTFS:9000", "local-data", true},
		{"the same name on a different port is a different bucket", "t1", AuthModeStatic, "http://rustfs:9001", "local-data", false},
		{"the same name on a different host is a different bucket", "t1", AuthModeStatic, "http://other:9000", "local-data", false},
		{"the same name on AWS is not the self-hosted bucket", "t1", AuthModeAssumeRole, "", "local-data", false},
		{"a tenant's own bucket may be saved again", "t2", AuthModeAssumeRole, "", "aws-data", false},
		{"a tenant's own bucket may be saved again through another endpoint", "t3", AuthModeStatic, "http://rustfs:9000/", "local-data", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckNotShared(tt.tenant, tt.authMode, tt.endpoint, tt.bucket, others)
			if tt.wantErr && !errors.Is(err, ErrBucketInUse) {
				t.Fatalf("err = %v, want ErrBucketInUse", err)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
		})
	}

	t.Run("no other tenants", func(t *testing.T) {
		if err := CheckNotShared("t1", AuthModeAssumeRole, "", "any", nil); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
}
