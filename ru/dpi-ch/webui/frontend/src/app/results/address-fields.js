const ipKindLabels = {
  loopback: 'Loopback',
  private: 'Private network',
  'link-local': 'Link-local',
  shared: 'Shared address (CGNAT)',
  unspecified: 'Unspecified',
};

export const ipKindLabel = kind => Object.hasOwn(ipKindLabels, kind) ? ipKindLabels[kind] : undefined;

export const addressColumns = [
  { key: 'Ip', label: 'IP', compact: true },
  { key: 'Subnet', label: 'Subnet', compact: true },
  { key: 'Asn', label: 'AS', compact: true },
  { key: 'Org', label: 'Org' },
  { key: 'Location', label: 'Loc', compact: true, kind: 'location' },
];

export const addressFields = address => addressColumns.map(({ key, label, kind }) => ({
  key, label, kind, value: address[key],
}));
