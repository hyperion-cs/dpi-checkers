import {
  blockedBySniReason,
  dnsLocalAddrReason,
  dnsNoAddrReason,
  dnsNotFoundReason,
} from './reasons.js';

const supportedVersion = 1;
const maxReportBytes = 16_777_216;
const legacySniBlockMessage = 'TLS blocked by SNI';
const jsonInteger = /^-?\d+$/;
const jsonHasSource = JSON.parse('0', (_key, _value, context) => context?.source) === '0';
const isRecord = value => value !== null && typeof value === 'object' && !Array.isArray(value);
const isVersionKey = key => key.toLowerCase() === 'version';

const invalidReport = () => new Error('This file does not match the ALL report format.');

const scalar = type => value => {
  if (typeof value !== type) throw invalidReport();
  return value;
};

const record = fields => {
  const keys = new Map(Object.keys(fields).map(key => [key.toLowerCase(), key]));
  return value => {
    if (!isRecord(value)) throw invalidReport();
    const result = {};
    for (const [inputKey, input] of Object.entries(value)) {
      const key = keys.get(inputKey.toLowerCase());
      if (key !== undefined) result[key] = input == null ? input : fields[key](input);
    }
    return result;
  };
};

const emptyRecord = () => ({});

const array = (decode, empty = emptyRecord) => value => {
  if (!Array.isArray(value)) throw invalidReport();
  return value.map(item => item === null ? empty() : decode(item));
};

const map = decode => value => {
  if (!isRecord(value)) throw invalidReport();
  return Object.fromEntries(Object.entries(value).map(([key, item]) => [key, item === null ? null : decode(item)]));
};

const text = scalar('string');
const number = value => {
  const numeric = typeof value === 'bigint' ? Number(value) : value;
  if (!Number.isFinite(numeric)) throw invalidReport();
  return numeric;
};
const boolean = scalar('boolean');
const statusDetail = record({ Endpoint: text, Detail: text });
const status = record({ Code: text, Msg: text, Reason: text, Details: array(statusDetail) });
const address = { Ip: text, IpKind: text, Subnet: text, Asn: text, Org: text, Location: text };
const providerReport = record({ Status: status, Providers: map(array(status)) });
const alive = value => {
  const result = status(value);
  if (result.Code === 'ERR' && !result.Reason && result.Msg === legacySniBlockMessage) result.Reason = blockedBySniReason;
  if ((result.Code === 'ERR' && result.Reason === blockedBySniReason) ||
      (result.Code === 'DNS_PROBLEM' &&
        (result.Reason === dnsNotFoundReason || result.Reason === dnsLocalAddrReason || result.Reason === dnsNoAddrReason))) {
    result.Code = 'DETECTED';
  }
  return result;
};

const host = record({
  Group: text, Org: text, AS: text, Location: text, IP: text, IpKind: text, Port: number, Sni: text, Prefix: text,
  Alive: alive, Tcp1620: status, Siberian: status, BurstTxKbps: number, BurstRxKbps: number,
  Http: record({ Proto: text, Status: number, Server: text, Location: text, AltSvc: text }),
  TcpMs: number, TlsMs: number, HttpMs: number,
  Tls: record({
    V: text, Alpn: text, Cipher: text, Issuer: text, NotBefore: text, NotAfter: text,
    Fingerprint: text, Chain: array(text, () => ''), SelfSigned: boolean, Untrusted: boolean, HostnameMismatch: boolean, HostnameUnchecked: boolean,
    Cn: text, San: array(text, () => ''),
  }),
});

const decodeSections = record({
  Whoami: record({ ...address, Status: status, TtlbMs: number }),
  CidrWhitelist: record({ Status: status }),
  Dns: record({
    System: record({ Status: status, Statuses: array(status) }),
    Leak: record({ Status: status, Verdict: status, Items: array(record(address)) }),
    Plain: providerReport,
    Doh: providerReport,
  }),
  Webhost: map(record({ FarmTimeout: boolean, Status: status, Items: array(host) })),
});

const decodeFormat = async source => {
  if (jsonHasSource) {
    try {
      return JSON.parse(source, (key, value, context) =>
        isVersionKey(key) && typeof value === 'number' && jsonInteger.test(context?.source)
          ? BigInt(context.source)
          : value);
    } catch (error) {
      if (!(error instanceof SyntaxError)) throw error;
    }
  }
  const { parse } = await import('yaml');
  try {
    return parse(source, { intAsBigInt: true, maxAliasCount: 0 });
  } catch {
    throw new Error('This file could not be read as JSON or YAML.');
  }
};

export const parseReport = async source => {
  const raw = await decodeFormat(source);
  const version = isRecord(raw)
    ? Object.entries(raw).findLast(([key]) => isVersionKey(key))?.[1]
    : undefined;
  if (version == null || version === 0n) throw new Error('Select an ALL report with Version 1.');
  if (typeof version !== 'bigint') throw new Error('The ALL report version must be an integer.');
  if (version !== BigInt(supportedVersion)) throw new Error('This ALL report version is unsupported. Version 1 is required.');

  const report = { Version: supportedVersion, ...decodeSections(raw) };
  report.Webhost = Object.fromEntries(
    Object.entries(report.Webhost ?? {}).filter(([, group]) => group?.Items || group?.FarmTimeout || group?.Status),
  );
  if (!report.Whoami && !report.CidrWhitelist && !Object.keys(report.Webhost).length
    && ![report.Dns?.System, report.Dns?.Leak, report.Dns?.Plain, report.Dns?.Doh].some(Boolean)) {
    throw new Error('This ALL report contains no check results.');
  }
  return report;
};

export const readReportFile = async file => {
  if (file.size > maxReportBytes) throw new Error('Select an ALL report up to 16 MiB.');
  return parseReport(await file.text());
};
