const labelPart = /^([a-zA-Z0-9]([-a-zA-Z0-9_.]*[a-zA-Z0-9])?)$/;
const prefixPart = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;
export function validKey(key: string) {
  const parts = key.split('/');
  const name = parts.pop() || '';
  return name.length <= 63 && labelPart.test(name) && (parts.length === 0 ||
    (parts.length === 1 && parts[0].length <= 253 && parts[0].split('.').every(part => prefixPart.test(part))));
}

export function validValue(value:string) {
  return value.length<=63 && (!value || labelPart.test(value));
}

export function validPairs(pairs:string[][]) {
  return pairs.every(p=>p.length===2 && validKey(p[0]) && validValue(p[1])) &&
    new Set(pairs.map(([k])=>k)).size===pairs.length;
}
