package cloud

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// The vectors are AWS's published Signature Version 4 test suite cases
// get-vanilla, post-vanilla and get-vanilla-query-order-key-case.
func TestSignV4Vectors(t *testing.T) {
	now := time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)
	creds := AWSCredentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}
	for _, tc := range []struct{ method, url, sig string }{
		{"GET", "https://example.amazonaws.com/", "5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"},
		{"POST", "https://example.amazonaws.com/", "5da7c1a2acd57cee7505fc6676e4e544621c30862966e37dddb68e92efbe5d6b"},
		{"GET", "https://example.amazonaws.com/?Param2=value2&Param1=value1", "b97d918cfa904a5beff61c982a1b6f458b799221646efd99d3219ec94cdf2500"},
	} {
		req, _ := http.NewRequest(tc.method, tc.url, nil)
		if err := SignV4(req, nil, creds, "us-east-1", "service", now); err != nil {
			t.Fatal(err)
		}
		want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=" + tc.sig
		if got := req.Header.Get("Authorization"); got != want {
			t.Errorf("%s %s:\n got %s\nwant %s", tc.method, tc.url, got, want)
		}
		if req.Header.Get("X-Amz-Date") != "20150830T123600Z" {
			t.Errorf("date %s", req.Header.Get("X-Amz-Date"))
		}
	}
}

// TestSignV4Bedrock checks against signatures the AWS SDK for Go v2
// computed for the same requests: a model ID with a colon in the path, a
// body, Content-Type and a session token.
func TestSignV4Bedrock(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	body := `{"anthropic_version":"bedrock-2023-05-31","messages":[]}`
	for _, tc := range []struct{ url, token, sig string }{
		{"https://bedrock-runtime.us-east-1.amazonaws.com/model/us.anthropic.claude-sonnet-4-5-20250929-v1%3A0/invoke", "", "cdc0f34cf98f2317cfcd20d8a0a8b0f3e8b6550f1de47cda1e3681fc8722b544"},
		{"https://bedrock-runtime.us-east-1.amazonaws.com/model/us.anthropic.claude-sonnet-4-5-20250929-v1%3A0/invoke", "SESSION", "42febcc5f7e1748003d50dcdb1a30926784d0f6ff07523a73bdf1edfdccc8c9f"},
		{"https://bedrock-runtime.us-east-1.amazonaws.com/model/anthropic.claude-3-haiku-20240307-v1:0/invoke-with-response-stream", "", "59f45f14ec72e2cdded90cab8d0b2fe1822837a01420385508e6ce1bc1517ae3"},
		{"https://bedrock-runtime.us-east-1.amazonaws.com/model/anthropic.claude-3-haiku-20240307-v1:0/invoke-with-response-stream", "SESSION", "d0ee1e658a443cec614bdf3720773283dff84559c6285a70bc99306362c1535c"},
		{"https://example.amazonaws.com/a%20b/c?b=2&a=1&a=0&x=y%2Fz", "", "535b5a65bf4891351975d5ae9bdcb49cab246c80b74be51c6f71a07958435512"},
		{"https://example.amazonaws.com/a%20b/c?b=2&a=1&a=0&x=y%2Fz", "SESSION", "98b0c4808be8403e8171b42a84d0ab3b2191c59953ff967596fbcadb7cd7624b"},
	} {
		req, _ := http.NewRequest("POST", tc.url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if err := SignV4(req, []byte(body), AWSCredentials{AccessKeyID: "AKID", SecretAccessKey: "SECRET", SessionToken: tc.token}, "us-east-1", "bedrock", now); err != nil {
			t.Fatal(err)
		}
		if got := req.Header.Get("Authorization"); !strings.HasSuffix(got, "Signature="+tc.sig) {
			t.Errorf("%s (token %q): %s", tc.url, tc.token, got)
		}
		if tc.token != "" && req.Header.Get("X-Amz-Security-Token") != tc.token {
			t.Error("session token not sent")
		}
	}
}

func TestParseAWSCredentials(t *testing.T) {
	if c, ok := ParseAWSCredentials("AK:SK"); !ok || c.AccessKeyID != "AK" || c.SecretAccessKey != "SK" || c.SessionToken != "" {
		t.Errorf("%+v", c)
	}
	if c, ok := ParseAWSCredentials("AK:SK:TOKEN:with:colons"); !ok || c.SessionToken != "TOKEN:with:colons" {
		t.Errorf("%+v", c)
	}
	for _, bad := range []string{"ABSKbedrockapikey", ":SK", "AK:", ""} {
		if _, ok := ParseAWSCredentials(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
	req, _ := http.NewRequest("GET", "https://x.amazonaws.com/", nil)
	if err := SignV4(req, nil, AWSCredentials{}, "r", "s", time.Now()); err == nil {
		t.Error("empty credentials signed")
	}
}

func TestCanonical(t *testing.T) {
	if got := canonicalPath(""); got != "/" {
		t.Errorf("empty path %q", got)
	}
	if got := canonicalPath("/model/a%3Ab/invoke"); got != "/model/a%253Ab/invoke" {
		t.Errorf("path %q", got)
	}
	if got := canonicalQuery("b=2&a=x+y&a=%2F&&c"); got != "a=%2F&a=x%20y&b=2&c=" {
		t.Errorf("query %q", got)
	}
	if got := unescape("%zz%4"); got != "%zz%4" {
		t.Errorf("malformed escape %q", got)
	}
}
