package main

import (
	"fmt"
	"strings"

	"github.com/guardana/control/internal/gatewayconfig"
)

// The answers to a credential in a configuration file others may read. Under
// dev the plane's collector and its credential are dev's, so the file's mode is
// the one answer a demo may give; a decision point's credential has no file of
// its own under any command.
const (
	useCredentialFile = "the credential; put the collector's credential in " + gatewayconfig.AuthorizationFileKey +
		", a file of mode 0600 that the plane's account owns"
	closeTheFile = "any credential it holds; give the file mode 0600 and the plane's account as its owner"
)

// readableRisks names each key that starts with prefix and holds a credential
// the configuration file sets while its group or others may read the file, and
// the file, never the value.
func readableRisks(prefix, answer string) func(cfg *gatewayconfig.Config) []string {
	return func(cfg *gatewayconfig.Config) []string {
		keys, mode := cfg.CredentialsOthersMayRead()
		var risks []string
		for _, key := range keys {
			if strings.HasPrefix(key, prefix) {
				risks = append(risks, fmt.Sprintf("%s is set in %s, which its group or others may read (mode %04o), so they may read %s",
					key, cfg.File(), mode, answer))
			}
		}
		return risks
	}
}

// missingCredentialRisk names an export whose Authorization header is missing
// or holds only spaces, which the exporter sends as no value.
func missingCredentialRisk(cfg *gatewayconfig.Config) []string {
	if value := cfg.Export.Headers[gatewayconfig.AuthorizationHeader]; strings.Trim(value, " \t") != "" {
		return nil
	}
	return []string{fmt.Sprintf("export: no value in %s%s and no %s, so the export carries no credential and the collector may refuse it",
		gatewayconfig.HeadersPrefix, gatewayconfig.AuthorizationHeader, gatewayconfig.AuthorizationFileKey)}
}
