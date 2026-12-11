package registry

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
)

type Identity struct {
	ClientVersion            string   `json:"clientVersion"`
	BuildRevision            string   `json:"buildRevision"`
	VersionEnvOverride       string   `json:"versionEnvOverride"`
	BuildRevisionEnvOverride string   `json:"buildRevisionEnvOverride"`
	NPMAutoRefresh           bool     `json:"npmAutoRefresh"`
	Entrypoint               string   `json:"entrypoint"`
	UserAgentTemplate        string   `json:"userAgentTemplate"`
	BillingHeaderTemplate    string   `json:"billingHeaderTemplate"`
	SentinelSystemPrompt     string   `json:"sentinelSystemPrompt"`
	HeaderOrder              []string `json:"headerOrder"`
	BodyFieldOrder           []string `json:"bodyFieldOrder"`
	Stainless                struct {
		Lang           string `json:"lang"`
		Runtime        string `json:"runtime"`
		PackageVersion string `json:"packageVersion"`
		RuntimeVersion string `json:"runtimeVersion"`
		OS             string `json:"os"`
		Arch           string `json:"arch"`
		RetryCount     string `json:"retryCount"`
		TimeoutSeconds string `json:"timeoutSeconds"`
	} `json:"stainless"`
	CCH struct {
		Algorithm           string `json:"algorithm"`
		SeedHex             string `json:"seedHex"`
		MaskHex             string `json:"maskHex"`
		TokenWidth          int    `json:"tokenWidth"`
		Placeholder         string `json:"placeholder"`
		SystemAnchor        string `json:"systemAnchor"`
		LegacyAnchor        string `json:"legacyAnchor"`
		EmptyModelRegex     string `json:"hashViewEmptyModelRegex"`
		StripMaxTokensRegex string `json:"hashViewStripMaxTokensRegex"`
	} `json:"cch"`
}

func (i Identity) Resolved() (Identity, error) {
	if v := os.Getenv(i.VersionEnvOverride); v != "" {
		i.ClientVersion = v
	}
	if v := os.Getenv(i.BuildRevisionEnvOverride); v != "" {
		i.BuildRevision = v
	}
	for _, v := range []string{i.ClientVersion, i.BuildRevision, i.Entrypoint, i.UserAgentTemplate, i.BillingHeaderTemplate, i.SentinelSystemPrompt, i.Stainless.Lang, i.Stainless.Runtime, i.Stainless.PackageVersion, i.Stainless.RuntimeVersion, i.Stainless.OS, i.Stainless.Arch, i.Stainless.RetryCount, i.Stainless.TimeoutSeconds} {
		if v == "" || strings.ContainsAny(v, "\r\n\x00") {
			return i, errors.New("invalid CC identity")
		}
	}
	if i.NPMAutoRefresh || len(i.HeaderOrder) == 0 || len(i.BodyFieldOrder) == 0 || i.CCH.Algorithm != "xxhash64" || i.CCH.TokenWidth < 1 || i.CCH.TokenWidth > 16 || i.CCH.Placeholder == "" || i.CCH.SystemAnchor == "" || i.CCH.LegacyAnchor == "" {
		return i, errors.New("unsupported CC identity")
	}
	var legacy string
	if len(i.CCH.LegacyAnchor) < 4 || !strings.HasSuffix(i.CCH.LegacyAnchor, `:"`) || json.Unmarshal([]byte(i.CCH.LegacyAnchor[:len(i.CCH.LegacyAnchor)-2]), &legacy) != nil {
		return i, errors.New("invalid legacy CCH anchor")
	}
	if !strings.Contains(i.CCH.Placeholder, strings.Repeat("0", i.CCH.TokenWidth)) {
		return i, errors.New("invalid CCH placeholder")
	}
	for _, v := range []string{i.CCH.SeedHex, i.CCH.MaskHex} {
		if _, err := strconv.ParseUint(v, 0, 64); err != nil {
			return i, errors.New("invalid CCH parameters")
		}
	}
	for _, v := range []string{i.CCH.EmptyModelRegex, i.CCH.StripMaxTokensRegex} {
		if v == "" {
			return i, errors.New("missing CCH view")
		}
		if _, err := regexp.Compile(v); err != nil {
			return i, errors.New("invalid CCH view")
		}
	}
	for _, list := range [][]string{i.HeaderOrder, i.BodyFieldOrder} {
		seen := map[string]bool{}
		for _, v := range list {
			if v == "" || strings.ContainsAny(v, "\r\n:") || seen[strings.ToLower(v)] {
				return i, errors.New("invalid fingerprint order")
			}
			seen[strings.ToLower(v)] = true
		}
	}
	return i, nil
}
