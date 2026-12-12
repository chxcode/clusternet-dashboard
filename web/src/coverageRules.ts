export type Rule = { name: string; scope: 'all' | 'ids' | 'labels'; ids: string[]; labels: string; subscriptions: string[] };
export const selector = (text: string) => text.split(/[,，]/).map(s => s.trim().split('='));

export function validRule(rule: Rule) {
  const strings = (input: string[]) => Array.isArray(input) && input.every(v => typeof v === 'string' && v);
  if (!rule || !rule.name?.trim() || !strings(rule.ids) || !strings(rule.subscriptions) ||
    !rule.subscriptions.length || typeof rule.labels !== 'string') return false;
  if (rule.scope === 'ids') return !!rule.ids.length;
  if (rule.scope !== 'labels') return rule.scope === 'all';
  const labels = selector(rule.labels);
  return labels.every(parts => parts.length === 2 && !!parts[0] && !/\s/.test(parts.join(''))) &&
    labels.length === new Set(labels.map(([key]) => key)).size;
}

export function loadRules(key: string) {
  try {
    const raw = localStorage.getItem(key);
    const rules: Rule[] = JSON.parse(raw ?? '[]');
    if (Array.isArray(rules) && rules.every(validRule)) return { rules, raw, temporary: false };
  } catch { /* Malformed or inaccessible storage should never be overwritten. */ }
  return { rules: [] as Rule[], raw: null, temporary: true };
}
