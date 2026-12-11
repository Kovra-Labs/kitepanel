// WAF rule names shared by the WAF pages.

export const ruleLabels: Record<string, string> = {
  sqli: 'SQL injection',
  xss: 'Cross-site scripting',
  traversal: 'Path traversal',
  scanner: 'Scanner probe',
  'bad-ua': 'Malicious bot',
  cc: 'Rate limit (CC)',
  region: 'Blocked region',
  blacklist: 'Block list',
  custom: 'Custom rule',
}

// The attack map colours four groups, not nine rules: few enough to tell apart.
export type RuleGroup = 'injection' | 'probe' | 'flood' | 'access'

export const ruleGroups: { key: RuleGroup; label: string; color: string; rules: string[] }[] = [
  { key: 'injection', label: 'Injection', color: 'var(--kp-attack-1)', rules: ['sqli', 'xss', 'traversal'] },
  { key: 'probe', label: 'Scanners & bots', color: 'var(--kp-attack-2)', rules: ['scanner', 'bad-ua'] },
  { key: 'flood', label: 'Flood', color: 'var(--kp-attack-3)', rules: ['cc'] },
  { key: 'access', label: 'Access rules', color: 'var(--kp-attack-4)', rules: ['region', 'blacklist', 'custom'] },
]

export function ruleColor(rule: string): string {
  return (ruleGroups.find((g) => g.rules.includes(rule)) ?? ruleGroups[3]).color
}
