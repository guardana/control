package main

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/guardana/control/internal/gatewayconfig"
	"github.com/guardana/control/internal/listenerauth"
)

// plainListenerRisk names what a listener off loopback leaves open: it has no
// TLS, so every token it reads crosses in the clear. Under runs.dir a call
// needs a run token, so there the risk is who reads that token, not that
// anyone may call.
func plainListenerRisk(cfg *gatewayconfig.Config) []string {
	if !cfg.ListenerOffLoopback() {
		return nil
	}
	const (
		open  = "listener.address is not a loopback address: the listener speaks plain HTTP, so whoever sits on the path to it can read and change every call and answer"
		bound = "; the plane decides and records each call and secures nothing else on that path, so put a proxy that terminates TLS"
		alone = " in front of it, and bind listener.address to loopback or let the proxy alone reach it"
	)
	anonymous, runs := cfg.Listener.AuthenticatorKind == string(listenerauth.KindNone), cfg.Runs.Dir != ""
	switch {
	case anonymous && runs:
		return []string{open + ", the run token of each call with them, and call as that run while it stands" + bound + alone}
	case anonymous:
		return []string{open + ", and under listener.authenticator.kind none every caller is served as the configured principal" +
			bound + " and authenticates callers" + alone}
	case runs:
		return []string{open + ", a caller's token and the run token of each call with them, so neither proves who called, " +
			"and whoever reads both can call as that caller in that run while it stands" + bound + alone}
	}
	return []string{open + ", a caller's token with them, so a token does not prove who called" + bound + alone}
}

// plainUpstreamRisk names each upstream asked over http off loopback.
func plainUpstreamRisk(cfg *gatewayconfig.Config) []string {
	var risks []string
	for _, key := range cfg.PlaintextUpstreams() {
		risks = append(risks, key+" is an http URL whose host is not a loopback address: calls, answers and any credential in the URL cross in the clear, "+
			"so whoever sits on the path can read and change them or answer as the upstream; the plane decides and records each call and secures nothing else on that path, "+
			"so use an https URL")
	}
	return risks
}

// plainProxyRisk names a decision point's proxy asked with a credential over
// http off loopback, and never the credential.
func plainProxyRisk(cfg *gatewayconfig.Config) []string {
	u, err := url.Parse(cfg.PDP.Proxy)
	if err != nil {
		return nil // the decision point's client refuses it, so nothing is sent
	}
	password, _ := u.User.Password()
	ip := net.ParseIP(u.Hostname())
	loopback := u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	if u.Scheme != "http" || loopback || u.User.Username() == "" && password == "" {
		return nil
	}
	return []string{gatewayconfig.PDPProxyKey + " is an http URL whose host is not a loopback address: the credential in the URL crosses to the proxy in the clear, " +
		"and whoever sits on the path can read it and use the proxy with it, so use an https URL; " +
		"a question to the decision point is inside TLS only where pdp.identifier is an https URL"}
}

// credentialRisks is readableRisks, the same keys where the file's mode is
// closed and an access control list may let another account read or change it,
// and for the proxy's key plainProxyRisk. None names a value.
func credentialRisks(prefix, answer string) func(cfg *gatewayconfig.Config) []string {
	byMode := readableRisks(prefix, answer)
	return func(cfg *gatewayconfig.Config) []string {
		risks := byMode(cfg)
		keys, err := cfg.CredentialsAListMayOpen()
		for _, key := range keys {
			if strings.HasPrefix(key, prefix) {
				risks = append(risks, listedRisk(key, cfg.File(), err))
			}
		}
		if prefix == gatewayconfig.PDPProxyKey {
			risks = append(risks, plainProxyRisk(cfg)...)
		}
		return risks
	}
}

// listedRisk is the risk of key in a file that carries an access control list,
// or of which unknown says why that is not known.
func listedRisk(key, file string, unknown error) string {
	if unknown != nil {
		return fmt.Sprintf("%s is set in %s, and whether the file carries an access control list is not known (%v), "+
			"so an account such a list names may read or change the file, and any credential it holds, whatever the file's mode says", key, file, unknown)
	}
	return fmt.Sprintf("%s is set in %s, which carries an access control list, so an account the list names may read or change the file, "+
		"and any credential it holds, whatever the file's mode says; remove the list", key, file)
}

// configurationFile is what the warning of the file itself is listed under.
const configurationFile = "the configuration file"

// listedFileRisk names a configuration file that carries an access control
// list, or of which that is not known, whatever the file holds: an account that
// may write it may change every key in it.
func listedFileRisk(cfg *gatewayconfig.Config) []string {
	const rewrites = "may read or change the file whatever its mode says, and with it the plane's mode, policy.public_key and upstreams"
	listed, err := cfg.FileCarriesAList()
	switch {
	case err != nil:
		return []string{fmt.Sprintf("whether %s %s carries an access control list is not known (%v), so an account such a list names %s",
			configurationFile, cfg.File(), err, rewrites)}
	case listed:
		return []string{fmt.Sprintf("%s %s carries an access control list, so an account the list names %s; remove the list",
			configurationFile, cfg.File(), rewrites)}
	}
	return nil
}
