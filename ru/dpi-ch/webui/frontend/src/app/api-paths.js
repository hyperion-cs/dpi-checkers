import routes from '../../routes.json' with { type: 'json' };

const { prefix, socket, report } = routes.api;
const reportFilePlaceholder = '{file}';

export const socketPath = prefix + socket;

export const reportPath = (runId, format) =>
  prefix + report.replace(reportFilePlaceholder, encodeURIComponent(`${runId}.${format}`));

export const reportDownloads = run => !run?.downloadable ? [] : ['json', 'yaml'].map(format => ({
  format,
  label: `Download .${format}`,
  href: reportPath(run.id, format),
  download: '',
}));
