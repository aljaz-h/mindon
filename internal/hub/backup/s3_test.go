package backup

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// The "GET Object" example from the AWS SigV4 documentation ("Signature
// Calculations for the Authorization Header: Transferring Payload in a
// Single Chunk").
func TestSigV4DocumentationExample(t *testing.T) {
	c, err := newS3(S3{Endpoint: "https://s3.amazonaws.com", Region: "us-east-1", Bucket: "examplebucket",
		AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"})
	if err != nil {
		t.Fatal(err)
	}
	c.now = func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) }
	u, _ := c.objectURL("test.txt")
	req, _ := http.NewRequest(http.MethodGet, u.String(), nil)
	req.Header.Set("Range", "bytes=0-9")
	c.sign(req, emptySHA256)
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// "GET Bucket (List Objects)" example: query string signing.
func TestSigV4ListExample(t *testing.T) {
	c, _ := newS3(S3{Endpoint: "https://s3.amazonaws.com", Region: "us-east-1", Bucket: "examplebucket",
		AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"})
	c.now = func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) }
	u, _ := c.objectURL("")
	u.RawQuery = "max-keys=2&prefix=J"
	req, _ := http.NewRequest(http.MethodGet, u.String(), nil)
	c.sign(req, emptySHA256)
	if got := req.Header.Get("Authorization"); !strings.HasSuffix(got, "Signature=34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7") {
		t.Fatalf("got %s", got)
	}
}

func TestObjectURL(t *testing.T) {
	c, _ := newS3(S3{Endpoint: "minio.local:9000/", Bucket: "b", AccessKey: "a", SecretKey: "s", PathStyle: true, Prefix: "/mindon/"})
	u, _ := c.objectURL(c.key("mindon 1.db"))
	if u.String() != "https://minio.local:9000/b/mindon/mindon%201.db" {
		t.Fatalf("path style: %s", u)
	}
}
