import {
  blockedBySniReason,
  cidrDetectedReason,
  dnsConfigSkipReason,
  dnsLeakNonRuReason,
  dnsLocalAddrReason,
  dnsNoAddrReason,
  dnsNotFoundReason,
  dohNon2xxReason,
} from '../../reports/reasons.js';

const summaryTones = new Map([
  ['Done', 'ok'],
  ['Detected', 'detected'],
  ['Incomplete', 'incomplete'],
  ['Error', 'error'],
  ['Canceled', 'warning'],
]);
const nonSuccessHttp = 'The DoH server returned an HTTP status outside the success range.';
const unavailableMetadata = {
  tone: 'error', label: 'IP metadata unavailable',
  explanation: 'Network metadata could not be loaded. Other available results are shown.',
};
const dnsProblem = {
  tone: 'error', label: 'DNS problem',
  explanation: 'A DNS lookup failed before the check could reach a verdict.',
};
const outcomes = new Map([
  ['OK', { tone: 'ok' }],
  ['NOT_DETECTED', { tone: 'ok', label: 'Not detected' }],
  ['OK_CUSTOM_HTTP', { tone: 'alternate', label: 'Custom HTTP' }],
  ['DETECTED', { tone: 'detected', label: 'Detected', explanation: 'The probe matched the check’s criteria for possible filtering.' }],
  ['PROVIDER_HIJACKING', { tone: 'detected', label: 'Provider hijacking', explanation: 'The DNS identity probe resolved outside the expected network for this provider.' }],
  ['RESPONSE_SPOOFING', { tone: 'detected', label: 'Response spoofing', explanation: 'A DNS response contained addresses outside the expected networks for the test name.' }],
  ['NXDOMAIN_SPOOFING', { tone: 'detected', label: 'NXDOMAIN spoofing', explanation: 'The resolver reported that a known test name did not exist.' }],
  ['BOOTSTRAP_SPOOFING', { tone: 'detected', label: 'Bootstrap spoofing', explanation: 'The DoH endpoint resolved outside its expected networks before the HTTPS probe.' }],
  ['PROVIDER_TIMEOUT', { tone: 'timeout', label: 'Timeout', explanation: 'The provider did not finish responding before the check’s deadline.' }],
  ['CANCELED', { tone: 'warning', label: 'Canceled', explanation: 'This check was canceled before it could finish.' }],
  ['SKIP', { tone: 'skipped', label: 'Skipped', explanation: 'This probe did not run.' }],
  ['EMPTY_BOOTSTRAP', { tone: 'incomplete', label: 'Empty bootstrap', explanation: 'The DoH endpoint name did not resolve to any addresses for the HTTPS probe.' }],
  ['NOT_SUPPORTED_BY_HOST', { tone: 'incomplete', label: 'Not supported by host', explanation: 'The host could not complete the probe required by this check.' }],
  ['IP_METADATA_UNAVAILABLE', unavailableMetadata],
  ['INCOMPLETE', { tone: 'incomplete', label: 'Incomplete', explanation: 'Some scheduled probes did not run.' }],
  ['ERR', { tone: 'error' }],
  ['WARNING', { tone: 'warning' }],
  ['INETUTIL_ERR', { tone: 'error' }],
  ['INTERNAL_ERR', { tone: 'error', label: 'Internal error', explanation: 'The check failed before it could produce a verdict.' }],
  ['DNS_PROBLEM', dnsProblem],
  ['LOOKUP_ERR', dnsProblem],
  ['NO_INTERNET_ACCESS', { tone: 'error', label: 'No Internet access', explanation: 'The check could not reach its Internet test resources, including those expected to be whitelisted.' }],
  ['INVALID_HTTPS_CERT', { tone: 'error', label: 'Invalid HTTPS certificate', explanation: 'The resolver’s HTTPS certificate could not be verified.' }],
  ['NON_2XX_RESP', { tone: 'error', label: 'Non-2xx response', explanation: nonSuccessHttp }],
]);
const statusCauses = new Map([
  [cidrDetectedReason, 'The reachability probes matched the pattern the check uses to identify a CIDR whitelist.'],
  [dnsConfigSkipReason, 'This provider has no endpoint configured for this DNS protocol.'],
  [dohNon2xxReason, nonSuccessHttp],
  [blockedBySniReason, 'The TLS probes indicated that the connection was blocked when using the server name.'],
  [dnsNotFoundReason, 'The system DNS resolver reported that this host does not exist (NXDOMAIN). If you know this domain exists, DNS responses may be spoofed; run the DNS check to verify.'],
  [dnsLocalAddrReason, 'The system DNS resolver returned a local/non-public address for this host. Public internet hosts are expected to resolve to a public IP; this often indicates DNS spoofing (or a local sinkhole/proxy). Run the DNS check to verify.'],
  [dnsNoAddrReason, 'The system DNS resolver did not return any IPv4 addresses for this host. For public IPv4 services this can indicate DNS filtering (NODATA) by a censor, or an IPv6-only host.'],
  ['INETUTIL_ERR_TCP_CONN_TIMEOUT', 'The TCP connection timed out (no SYN-ACK received). For known public hosts this often indicates IP/TCP-level blocking by a censor (packet drop), though the host may also be unreachable.'],
  ['INETUTIL_ERR_TCP_CONN_RESET', 'The TCP connection was reset (RST). This often happens when a censor injects a TCP RST packet to block the connection, though the remote host can also reset it.'],
  ['INETUTIL_ERR_TCP_READ_TIMEOUT', ['The TCP probe hit its deadline while reading the response. This can indicate packet dropping by a censor.', 'Tcp 16-20 treats this timeout as a sign of possible filtering.']],
  ['INETUTIL_ERR_TCP_WRITE_TIMEOUT', ['The TCP probe hit its deadline while sending data. This can indicate packet dropping by a censor.', 'Tcp 16-20 treats this timeout as a sign of possible filtering.']],
  ['INETUTIL_ERR_TLS_HANDSHAKE_TIMEOUT', ['The TLS handshake did not finish before the deadline. This often indicates ClientHello/TLS dropping by a censor.', 'One or more TLS handshakes in the parallel series timed out. The Siberian check flags this pattern as possible filtering.']],
  ['INETUTIL_ERR_TLS_HANDSHAKE_FAIL', ['The TLS handshake failed. This can indicate interference by a censor or a TLS negotiation mismatch.', 'One or more TLS handshakes in the parallel series failed. The Siberian check flags this pattern as possible filtering.']],
  ['INETUTIL_ERR_TLS_WRITE_BROKEN_PIPE', 'The TLS connection closed while the probe was still sending data, so the probe could not finish.'],
  ['INETUTIL_ERR_TLS_BAD_RECORD_MAC', 'A TLS record failed its integrity check (bad record MAC). The connection probe could not finish.'],
  ['INETUTIL_ERR_TLS_INVALID_KEY_SHARE', 'The TLS handshake could not establish a shared key (invalid key share). The connection probe could not finish.'],
  ['INETUTIL_ERR_TCP_CONN_CLOSED', 'The TCP connection closed unexpectedly (EOF). This can indicate a censor terminating the connection or an abrupt close by the remote peer.'],
  ['INETUTIL_ERR_TLS_NOT_TLS', 'The response did not look like a TLS handshake. This can happen when a censor redirects HTTPS to a plain-HTTP block page or the endpoint does not speak TLS.'],
  ['INETUTIL_ERR_TLS_NO_ALPN', 'The server rejected the offered ALPN protocols (no application protocol).'],
  ['INETUTIL_ERR_TLS_UNRECOGNIZED_NAME', 'The server rejected the requested server name (SNI) with an unrecognized_name TLS alert.'],
  ['INETUTIL_ERR_TLS_CERTIFICATE_INVALID', 'The TLS certificate could not be verified. This can indicate a censor intercepting TLS or a misconfigured server.'],
  ['INETUTIL_ERR_TLS_INTERNAL', 'The peer reported a TLS internal error during the handshake.'],
  ['CHECKERS_DNS_ERR_LEAK_POSSIBLE', 'Traffic exits outside RU, while DNS queries go to Russian resolvers. If your traffic is routed through a tunnel or proxy, this likely indicates a DNS leak; Russian resolvers are also subject to filtering and spoofing by a censor.'],
  ['CHECKERS_DNS_ERR_LEAK_POSSIBLE_PARTIAL', 'Traffic exits outside RU, while some DNS queries still go to Russian resolvers. This often indicates a partial DNS leak; Russian resolvers are also subject to filtering and spoofing by a censor.'],
  ['CHECKERS_DNS_ERR_LEAK_ISP_RU', 'DNS queries use your Russian ISP’s resolvers. ISP DNS resolvers in RU are subject to filtering and response spoofing by a censor.'],
  ['CHECKERS_DNS_ERR_LEAK_ISP_RU_MIXED', 'Some DNS queries use your Russian ISP’s resolvers while others go outside RU. ISP resolvers in RU are subject to filtering and spoofing by a censor.'],
  ['CHECKERS_DNS_ERR_LEAK_MIXED', 'DNS queries are split between RU and non-RU resolvers (for example due to a secondary DNS server or unproxied IPv6 DNS). The RU portion is subject to filtering by a censor.'],
  ['CHECKERS_DNS_ERR_LEAK_RU', 'All discovered DNS resolvers are located in RU. They are subject to DNS filtering and response spoofing by a censor.'],
  [dnsLeakNonRuReason, 'All discovered DNS resolvers are located outside RU.'],
]);
const aliveWarnings = new Set(['INETUTIL_ERR_TLS_INVALID_KEY_SHARE', 'INETUTIL_ERR_TLS_BAD_RECORD_MAC']);
const aliveReasonLabels = new Map([
  [blockedBySniReason, 'Blocked by SNI'],
  [dnsNotFoundReason, 'dns: NXDOMAIN'],
  [dnsLocalAddrReason, 'dns: local IP'],
  [dnsNoAddrReason, 'dns: no IPv4 address'],
]);
const icons = { detected: 'error', error: 'error', timeout: 'warning', warning: 'warning' };
const detailPrefixes = {
  PROVIDER_HIJACKING: 'hijacked by',
  BOOTSTRAP_SPOOFING: 'resolved to',
  NXDOMAIN_SPOOFING: 'NXDOMAIN for',
};
const verdictByTone = { ok: 'Done', alternate: 'Done', detected: 'Detected', timeout: 'Timeout', error: 'Error' };

export const runStatus = { running: 'Checking...', done: 'Done', stopped: 'Canceled', error: 'Error' };

export const checkProgress = (ready, total, label, unit = '') => ({
  ready, total, label, text: `${ready} of ${total}${unit ? ' ' + unit : ''} ready...`,
});

export const hasIssueStatus = status => Boolean(status && (status.Code ? status.Code !== 'OK' : (status.Msg || status.Reason)));

export const resultSummary = (state, tone) =>
  state === 'Timeout' ? { label: 'Done', tone: 'warning' } : { label: state, tone: tone ?? summaryTones.get(state) };

export const dnsStatusKey = status => {
  const { Code, Reason, Msg } = status ?? {};
  // Named verdicts have a fixed meaning. Generic errors can carry distinct causes.
  if (Code !== 'SKIP' && outcomes.get(Code)?.label) return Code;
  return JSON.stringify([Code, Reason, Reason && Reason !== 'UNKNOWN' ? undefined : Msg]);
};

export const webhostCheckTone = (status, check) => {
  const code = status?.Code;
  if (code === 'OK_CUSTOM_HTTP') return 'ok';
  if (code === 'SKIP' || code === 'NOT_SUPPORTED_BY_HOST' ||
      (code === 'ERR' && (check === 'restriction' || aliveWarnings.has(status.Reason)))) return 'warning';
  return outcomes.get(code)?.tone ?? 'incomplete';
};

export const statusIcon = (tone, markSuccess) =>
  (tone === 'ok' || tone === 'alternate') && markSuccess ? 'check' : icons[tone];

export const statusPresentation = (status, { success = 'OK', markSuccess = false, webhostCheck, cidr } = {}) => {
  if (!status || !(status.Code || status.Msg || status.Reason)) return { label: '—' };
  const { Code, Reason } = status;
  const outcome = outcomes.get(Code);
  const acceptedDoh = Code === 'OK' && Reason === dohNon2xxReason;
  const leakNonRu = Code === 'OK' && Reason === dnsLeakNonRuReason;
  const tone = webhostCheck ? webhostCheckTone(status, webhostCheck) : (acceptedDoh ? 'alternate' : outcome?.tone ?? 'incomplete');

  const message = readableMessage(status);
  let label;
  if (webhostCheck === 'alive' && (Code === 'DETECTED' || Code === 'ERR')) {
    label = aliveReasonLabels.get(Reason) ?? message ?? (Code === 'DETECTED' ? outcome?.label : 'Check failed');
  } else if (!webhostCheck && !cidr && Code === 'DETECTED' && message) {
    label = message;
  } else {
    label = outcome?.label ?? message ?? (Code === 'ERR' || tone === 'error' ? 'Check failed' : 'Unknown');
  }
  if (Code === 'OK') label = acceptedDoh ? `${success} *` : (leakNonRu && message ? message : success);
  if (cidr && Code === 'NOT_DETECTED') label = "You're NOT under one";
  if (cidr && Code === 'DETECTED') label = "You're UNDER one";

  const result = { label, tone, icon: statusIcon(tone, markSuccess || !!webhostCheck || Code === 'NOT_DETECTED') };
  if ((tone === 'ok' && !leakNonRu) || Code === 'OK_CUSTOM_HTTP') return result;

  const causeEntry = statusCauses.get(Reason);
  const [explanation, detectionNote] = typeof causeEntry === 'string' ? [causeEntry] : (causeEntry ?? []);
  const resolvedCause = !explanation && message !== label ? message : undefined;
  const note = webhostCheck === 'restriction' && Code === 'DETECTED' ? detectionNote : undefined;
  const items = (status.Details ?? [])
    .map(({ Endpoint, Detail }) => formatDetailItem(Code, Endpoint, Detail && Detail !== resolvedCause && Detail !== label ? Detail : undefined))
    .filter(Boolean);
  return {
    ...result,
    details: {
      icon: leakNonRu ? 'check' : (tone === 'error' || tone === 'detected' ? 'error' : 'warning'),
      ...(acceptedDoh ? { label: success } : {}),
      cause: resolvedCause,
      explanation: [explanation ?? outcome?.explanation ?? (resolvedCause
        ? 'The check could not reach a conclusive result.'
        : 'The report contains no further details for this result.'), note].filter(Boolean).join(' '),
      ...(items.length ? { items } : {}),
    },
  };
};

export const checkVerdict = status => status?.Code === 'CANCELED'
  ? 'Canceled'
  : (verdictByTone[outcomes.get(status?.Code)?.tone] ?? 'Incomplete');

export const stepStateTone = (step, runState, canceled, hasWarn) => ({
  state: step.ready ? (canceled ? 'Canceled' : 'Done') : runStatus[runState],
  tone: step.ready && (step.state === 'timeout' || step.state === 'error' || hasWarn) ? 'warning' : undefined,
});

const readableMessage = ({ Code, Msg, Reason }) => {
  const message = Msg?.trim();
  return message && message !== Code && message !== Reason && !/^[A-Z0-9]+(?:_[A-Z0-9]+)+$/.test(message) ? message : undefined;
};

const formatDetailItem = (code, endpoint, detail) => {
  if (!endpoint && !detail) return '';
  if (!detail) return endpoint;
  const text = detailPrefixes[code] ? `${detailPrefixes[code]} ${detail}` : detail;
  return endpoint ? `${endpoint} => ${text}` : text;
};
