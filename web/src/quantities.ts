import type { Cluster } from './api';

// Fixed-point nanounits preserve Kubernetes precision, including millibytes.
// Validate the exponent before allocating large BigInt values.
const nano = 1_000_000_000n;
const decimal = new Map(Object.entries({n:-9, u:-6, m:-3, '':0, k:3, M:6, G:9, T:12, P:15, E:18}));
function parse(value?: string) {
  if (!value || value.length > 128) return;
  const parts = /^\+?(\d+\.?\d*|\.\d+)([KMGTPE]i|[numkMGTPE]|[eE][+-]?\d+)?$/.exec(value);
  if (!parts) return;
  const [,number,suffix = ''] = parts;
  const [whole,fraction = ''] = number.split('.');
  const binary = suffix.endsWith('i');
  const power = binary ? 0 : decimal.get(suffix) ?? Number(suffix.slice(1));
  if (!Number.isInteger(power) || Math.abs(power) > 128) return;
  const factor = binary ? 1024n ** BigInt('KMGTPE'.indexOf(suffix[0])+1) : 1n;
  const raw = BigInt(whole + fraction) * factor;
  const scale = 9 + power - fraction.length;
  const divisor = 10n ** BigInt(Math.max(0,-scale));
  const result = (raw * 10n ** BigInt(Math.max(0,scale)) + divisor - 1n) / divisor;
  return result <= 9223372036854775807n * nano ? result : undefined;
}

function display(key: string, n: bigint) {
  if (key === 'memory') {
    const [factor, unit] = ([[10n**12n,'TB'],[10n**9n,'GB'],[10n**6n,'MB'],[1000n,'KB'],[1n,'B']] as const)
      .find(([factor]) => factor * nano <= n) ?? [1n,'B'];
    const base = factor * nano;
    const hundredths = (100n * n + base / 2n) / base;
    if (!hundredths && n) return '< 0.01 B';
    return String(hundredths / 100n) + '.' + String(hundredths % 100n).padStart(2, '0') + ' ' + unit;
  }
  const fraction = String(n % nano).padStart(9,'0').replace(/0+$/, '');
  return String(n / nano) + (fraction ? '.' + fraction : '') + (key === 'cpu' ? ' 核' : '');
}

export function formatQuantity(key: string, raw?: string) {
  const n = parse(raw);
  return n === undefined ? '未上报' : display(key,n);
}

export function summarizeResources(clusters: Cluster[]) {
  const distinct = new Map(clusters.map(c => [(c.namespace ?? '') + '/' + c.name, c]));
  function sum(key: 'cpu' | 'memory', field: 'capacity' | 'allocatable') {
    let total = 0n, count = 0;
    for (const cluster of distinct.values()) {
      const amount = parse(cluster.evidence?.[field]?.[key]);
      if (amount === undefined) continue;
      total += amount;
      count++;
    }
    return { value: count ? display(key,total) : '未上报', count };
  }
  return {
    total: distinct.size,
    cpu: {capacity:sum('cpu','capacity'),allocatable:sum('cpu','allocatable')},
    memory: {capacity:sum('memory','capacity'),allocatable:sum('memory','allocatable')},
  };
}
