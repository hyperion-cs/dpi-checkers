package dns

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/subnetfilter"
)

func (p Plan) checkDohResult(ctx context.Context, index int) ([]error, []Finding) {
	const defDohPort = 443
	resolve := &p.cfg.Checkers.Dns.Resolve
	provider := resolve.Providers[index].DoH
	port := cmp.Or(p.dohPort, defDohPort)
	pctx, cancel := withProviderTimeout(ctx, resolve.DohOpt.ProviderTimeout)
	defer cancel()

	target := resolve.Targets[0].Host
	var findings []Finding
	for _, host := range provider.Hosts {
		if pctx.Err() != nil {
			break
		}
		ips, err := p.dohBootstrap(pctx, host, provider.Filter)
		if pctx.Err() != nil {
			break
		}
		if err != nil {
			log.Printf("dns doh: bootstrap %s: %v", host, err)
			var detail string
			if errors.Is(err, ErrDohBootstrapSpoofing) {
				detail = lookupIpDetail(pctx, ips)
			} else if dnsErr, ok := errors.AsType[*net.DNSError](err); ok {
				detail = dnsErr.Err
			}
			findings = append(findings, Finding{Err: err, Endpoint: host, Detail: detail})
			continue
		}
		for _, ip := range ips {
			if pctx.Err() != nil {
				break
			}
			if err := p.dohRaw(pctx, target, inetutil.TlsConnOpt{
				Ip: ip, Port: port, Sni: host, VerifyCertificate: true,
			}); err != nil {
				if pctx.Err() != nil {
					break
				}
				log.Printf("dns doh: %s via %s (%s): %v", target, host, ip, err)
				findings = append(findings, Finding{Err: err, Endpoint: fmt.Sprintf("%s (%s)", host, ip)})
			}
		}
	}
	return finishProvider(pctx, findings)
}

// The DoH host is resolved via the system resolver: that is the path a real client
// takes, so an A record spoofed on the way is exactly what has to be caught here.
func (p Plan) dohBootstrap(ctx context.Context, host, filter string) ([]netip.Addr, error) {
	qctx, cancel := withQueryTimeout(ctx, p.cfg.Checkers.Dns.Resolve.DohOpt.QueryTimeout)
	defer cancel()

	lookup := p.resolveHost
	if lookup == nil {
		lookup = inetutil.ResolveHost
	}
	raw, err := lookup(qctx, host)
	if err != nil {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		return nil, err
	}
	ips := ipv4Addrs(raw)
	if len(ips) == 0 {
		return nil, ErrDohBootstrapEmpty
	}
	if _, parseErr := netip.ParseAddr(host); parseErr != nil && hasNonPublicIp(ips) {
		log.Printf("dns doh: bootstrap spoofing %s: %v", host, ips)
		return ips, ErrDohBootstrapSpoofing
	}
	if filter == "" {
		return ips, nil
	}

	matches, err := p.matchFilter(qctx, subnetfilter.New(lookup), ips, filter)
	if err != nil {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		return nil, err
	}
	if !matches {
		log.Printf("dns doh: bootstrap spoofing %s: %v", host, ips)
		return ips, ErrDohBootstrapSpoofing
	}
	return ips, nil
}

func (p Plan) dohRaw(ctx context.Context, hostname string, tlsConnOpt inetutil.TlsConnOpt) error {
	const dnsMediaType = "application/dns-message"
	opt := p.cfg.Checkers.Dns.Resolve.DohOpt
	qctx, cancel := withQueryTimeout(ctx, opt.QueryTimeout)
	defer cancel()

	tlsConn, err := inetutil.GetHandshakedUTlsConn(qctx, tlsConnOpt)
	if errors.Is(err, inetutil.ErrTlsCertificateInvalid) {
		return ErrDohInsecure
	}
	if err != nil {
		return err
	}
	defer tlsConn.Close()

	query, err := prepareA(hostname)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, "https://"+tlsConnOpt.Sni+opt.Path, bytes.NewReader(query))
	if err != nil {
		return err
	}
	req.Close = true
	req.Header.Set("Content-Type", dnsMediaType)
	inetutil.SetHeaders(req.Header, opt.HttpStaticHeaders)

	resp, err := inetutil.TlsDoHttpRequest(qctx, tlsConn, req)
	if err != nil {
		return err
	}
	if err := inetutil.TlsDiscardHttpBody(qctx, resp.Body); err != nil {
		return err
	}
	if err := qctx.Err(); err != nil {
		return err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return ErrDohNon2xxResp
	}
	return nil
}

func prepareA(target string) ([]byte, error) {
	if !strings.HasSuffix(target, ".") {
		target += "."
	}
	name, err := dnsmessage.NewName(target)
	if err != nil {
		return nil, err
	}
	message := dnsmessage.Message{
		Header:    dnsmessage.Header{RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}},
	}
	return message.Pack()
}
