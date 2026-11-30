import { ipKindLabel } from '../address-fields.js';
import { statusPresentation } from '../status/status.js';
import { burstText, hostChecks } from './hosts.js';

const timingFields = [['TCP', 'TcpMs'], ['TLS', 'TlsMs'], ['HTTP', 'HttpMs']];

export const formatHostTarget = host => {
  const ip = host?.IP;
  if (!ip) return '';
  return host.Port > 0 ? (ip.includes(':') ? `[${ip}]:${host.Port}` : `${ip}:${host.Port}`) : ip;
};

export const formatCertValidity = (notBefore, notAfter, now = new Date()) => {
  const fromMs = notBefore ? Date.parse(notBefore) : NaN;
  const toMs = notAfter ? Date.parse(notAfter) : NaN;
  const [hasFrom, hasTo] = [Number.isFinite(fromMs), Number.isFinite(toMs)];
  if (!hasFrom && !hasTo) {
    return notAfter ? { label: 'Expires', value: String(notAfter), warning: false }
      : (notBefore ? { label: 'Period', value: String(notBefore), warning: false } : undefined);
  }
  const isoDay = ms => new Date(ms).toISOString().slice(0, 10);
  const nowMs = now.getTime();
  const [label, value] = hasFrom && hasTo ? ['Period', `${isoDay(fromMs)} .. ${isoDay(toMs)}`]
    : hasTo ? ['Expires', isoDay(toMs)] : ['Period', `from ${isoDay(fromMs)}`];
  if (hasTo && toMs < nowMs) return { label, value, warning: true, issue: 'expired' };
  if (hasFrom && fromMs > nowMs) return { label, value, warning: true, issue: 'not yet valid' };
  return { label, value, warning: false };
};

export const hostCertWarningSummary = (host, now = new Date()) =>
  summarizeCertWarnings(host?.Tls, host?.Tls && formatCertValidity(host.Tls.NotBefore, host.Tls.NotAfter, now));

export const formatHostTiming = host => timingFields
  .filter(([, key]) => host?.[key] != null)
  .map(([label, key]) => `${label} ${host[key]} ms`)
  .join('; ');

export const hostTotalTimingMs = host => {
  if (!host) return null;
  let total = 0;
  let any = false;
  for (const [, key] of timingFields) {
    const value = host[key];
    if (typeof value === 'number' && Number.isFinite(value)) {
      total += value;
      any = true;
    }
  }
  return any ? total : null;
};

export const hasHostCertificate = host => Boolean(
  hasCertCheckMetadata(host?.Tls) || host?.Tls?.Cn || host?.Tls?.San?.length || host?.Tls?.Chain?.length,
);

export const hostDetailRows = (host, now = new Date()) => {
  if (!host) return [];
  const rows = [];
  const push = (label, value, kind) => {
    if (value != null && value !== '') rows.push(kind ? { label, value, kind } : { label, value });
  };

  push('Group', host.Group);
  const target = formatHostTarget(host);
  if (target) {
    push('Target', target, 'copyable');
    const addrKind = ipKindLabel(host.IpKind);
    if (addrKind) {
      rows.push({
        label: 'Address type',
        value: `${addrKind} — non-public (local) address; public internet hosts are expected to resolve to a public IP.`,
        kind: 'status',
        tone: 'warning',
        icon: 'warning',
      });
    }
  } else if (host.Port > 0) push('Port', String(host.Port));
  push('SNI', host.Sni, 'copyable');
  push('Organization', host.Org);
  push('AS', host.AS, 'copyable');
  push('Prefix', host.Prefix, 'copyable');
  if (host.Location) push('Location', host.Location, 'location');

  const httpHead = [host.Http?.Proto, host.Http?.Status || undefined].filter(Boolean).join(' ');
  push('HTTP', [httpHead, host.Http?.Server, host.Http?.AltSvc ? `Alt-Svc ${host.Http.AltSvc}` : undefined].filter(Boolean).join('; '));
  push('Redirect', host.Http?.Location);
  push('TLS', [host.Tls?.V, host.Tls?.Alpn, host.Tls?.Cipher].filter(Boolean).join('; '));
  const certStatus = hostCertStatus(host.Tls, hostCertWarningSummary(host, now));
  if (certStatus) rows.push({ label: 'Certificate', ...certStatus });
  push('Timing', formatHostTiming(host));

  for (const { label, field, kind, success } of hostChecks) {
    const check = formatHostCheck(host[field], { success, markSuccess: true, webhostCheck: kind });
    if (check) rows.push({ label, ...check, kind: 'status' });
  }
  const fmtBurst = kbps => kbps == null ? '—' : `${burstText(kbps)} kb/s`;
  if (host.BurstTxKbps != null || host.BurstRxKbps != null) push('Burst', `Tx ${fmtBurst(host.BurstTxKbps)}; Rx ${fmtBurst(host.BurstRxKbps)}`);
  return rows;
};

export const hostCertificateRows = (host, now = new Date()) => {
  const tls = host?.Tls;
  if (!tls) return [];
  const rows = [];
  const validity = formatCertValidity(tls.NotBefore, tls.NotAfter, now);
  const certStatus = hostCertStatus(tls, summarizeCertWarnings(tls, validity));
  if (certStatus) rows.push({ label: 'Status', ...certStatus });
  if (tls.Issuer) rows.push({ label: 'Issuer', value: tls.Issuer });
  if (validity) rows.push(validity.warning ? { label: validity.label, value: validity.value, kind: 'status', tone: 'warning', icon: '' } : { label: validity.label, value: validity.value });
  if (tls.Fingerprint) {
    rows.push({
      label: 'SHA-256',
      value: tls.Fingerprint,
      display: Array.from(String(tls.Fingerprint)).slice(0, 7).join(''),
      kind: 'copyable',
    });
  }
  rows.push({ label: 'CN', value: tls.Cn || '—' });
  const n = tls.Chain?.length ?? 0;
  if (n > 1) tls.Chain.forEach((value, i) => rows.push({ label: `Chain #${n - i}`, value }));
  for (const value of tls.San ?? []) rows.push({ label: 'SAN', value });
  return rows;
};

const summarizeCertWarnings = (tls, validity) => {
  if (!tls) return '';
  const parts = [
    tls.SelfSigned ? 'self-signed' : tls.Untrusted ? 'untrusted' : '',
    tls.HostnameMismatch ? 'hostname mismatch' : '',
    validity?.issue ?? '',
  ].filter(Boolean);
  if (!parts.length) return '';
  const text = parts.join('; ');
  return text[0].toUpperCase() + text.slice(1);
};

const hasCertCheckMetadata = tls => Boolean(
  tls && (tls.Fingerprint || tls.NotBefore || tls.NotAfter || tls.Issuer ||
    tls.SelfSigned || tls.Untrusted || tls.HostnameMismatch || tls.HostnameUnchecked),
);

const hostCertStatus = (tls, warning) => warning
  ? { value: warning, kind: 'status', tone: 'warning', icon: 'warning' }
  : hasCertCheckMetadata(tls)
    ? { value: tls?.HostnameUnchecked ? 'Valid (no hostname check)' : 'Valid', kind: 'status', tone: 'ok', icon: 'check' }
    : undefined;

const formatHostCheck = (status, options) => {
  const presented = statusPresentation(status, options);
  if (!presented || presented.label === '—') return undefined;
  const parts = [presented.label, presented.details?.cause, ...(presented.details?.items ?? [])].filter(Boolean);
  return { value: parts.join('; '), tone: presented.tone, icon: presented.icon };
};
