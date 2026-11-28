// The settings that exist both per process (editor) and globally (Settings page); see README "Process settings".
import { SecretInfo, Settings } from './api';

export interface SettingField {
  name: string;
  label: string;
  /** A select; the first option is the backend's default. */
  options?: string[];
  /** A select of the secrets from GET /api/secrets. */
  secret?: boolean;
  /** The editor offers only the secrets with this host (the backend refuses others on save). */
  secretHost?: string;
  /** A checkbox, on or off by default; the default removes the attribute, the other state writes "false" or "true". */
  checkbox?: 'on' | 'off';
  number?: boolean;
  placeholder?: string;
  /** Shown only for this AI provider. */
  provider?: 'claude' | 'openai';
}

export interface SettingSection {
  title: string;
  /**
   * A process that sets one of these uses the whole section from its own settings, else the whole section
   * from the global ones (the backend's settingGroups). Without anchors each field falls back by itself.
   */
  anchors?: string[];
  /** Shown in the editor: what makes the process's own values count. */
  hint?: string;
  /** The editor adds the webhook URL buttons to this section. */
  webhook?: boolean;
  fields: SettingField[];
}

const SHARED: SettingSection[] = [
  {
    title: 'SMTP (send_mail)',
    anchors: ['smtpHost'],
    hint: 'With a host, all SMTP settings come from here; without one, all come from the global Settings.',
    fields: [
      { name: 'smtpHost', label: 'Host' },
      { name: 'smtpPort', label: 'Port', number: true, placeholder: '587 / 465 / 25 by TLS' },
      { name: 'smtpTLS', label: 'TLS', options: ['starttls', 'tls', 'none', 'auto'] },
      { name: 'smtpUser', label: 'User' },
      { name: 'smtpSecret', label: 'Password', secret: true },
      { name: 'smtpFrom', label: 'From address' },
    ],
  },
  {
    title: 'IMAP (receive_mail)',
    anchors: ['imapHost'],
    hint: 'With a host, all IMAP settings come from here; without one, all come from the global Settings.',
    fields: [
      { name: 'imapHost', label: 'Host' },
      { name: 'imapPort', label: 'Port', number: true, placeholder: '993 / 143 by TLS' },
      { name: 'imapTLS', label: 'TLS', options: ['tls', 'starttls', 'none'] },
      { name: 'imapUser', label: 'User' },
      { name: 'imapSecret', label: 'Password', secret: true },
    ],
  },
  {
    title: 'AI (ai_prompt)',
    anchors: ['aiProvider', 'aiBaseURL', 'aiSecret'],
    hint: 'With a provider, base URL or API key, all AI settings come from here; without them, all come from the global Settings.',
    fields: [
      { name: 'aiProvider', label: 'Provider', options: ['claude', 'openai'] },
      { name: 'aiModel', label: 'Model', placeholder: 'claude-opus-5-5', provider: 'claude' },
      { name: 'aiModel', label: 'Model', placeholder: 'e.g. llama3', provider: 'openai' },
      {
        name: 'aiBaseURL',
        label: 'Base URL',
        placeholder: 'http://localhost:11434/v1',
        provider: 'openai',
      },
      { name: 'aiSecret', label: 'API key (optional for local models)', secret: true },
      {
        name: 'aiFallback',
        label: 'Server-side refusal fallback',
        options: ['true', 'false'],
        provider: 'claude',
      },
    ],
  },
  {
    title: 'Process log',
    fields: [
      // A select, not a checkbox: a process must be able to say "true" over a global "false".
      { name: 'logEnabled', label: 'Write the process log', options: ['true', 'false'] },
      { name: 'logLevel', label: 'Level', options: ['info', 'debug', 'warn', 'error'] },
    ],
  },
];

/** Runner attributes of the root bpmn:process, read by the backend. */
export const PROCESS_SETTINGS: SettingSection[] = [
  ...SHARED,
  {
    title: 'Timer (timer start event)',
    fields: [{ name: 'timerEnabled', label: 'Enable schedule', checkbox: 'off' }],
  },
  {
    title: 'Webhook (webhook start event)',
    hint: 'A POST to the URL starts the process, as the user who saved it. The URL is a password: anyone who has it can start runs.',
    webhook: true,
    fields: [
      { name: 'webhookEnabled', label: 'Accept requests', options: ['false', 'true'] },
      {
        name: 'webhookSecret',
        label: 'Signature secret (host "webhook"; checks X-Hub-Signature-256)',
        secret: true,
        secretHost: 'webhook',
      },
    ],
  },
];

/** The settings of GET and PUT /api/settings. */
export const GLOBAL_SETTINGS: SettingSection[] = [
  ...SHARED,
  {
    title: 'Server log',
    fields: [
      { name: 'serverLogLevel', label: 'Level', options: ['info', 'debug', 'warn', 'error'] },
    ],
  },
  {
    title: 'Outbound allow-list',
    fields: [
      {
        name: 'outboundAllow',
        label: 'Internal hosts steps may reach',
        placeholder: 'e.g. localhost, mail.local, 10.0.0.0/8',
      },
    ],
  },
  {
    title: 'Retention',
    fields: [
      {
        name: 'runRetentionDays',
        label: 'Delete runs and process logs older than (days)',
        number: true,
        placeholder: 'empty: keep forever',
      },
    ],
  },
];

/**
 * The global setting that a process uses for field name of section while the field is empty, or '' when
 * there is none. value reads the process's own settings.
 */
export function globalDefault(
  section: SettingSection,
  name: string,
  globals: Settings,
  value: (name: string) => string,
): string {
  const own = section.anchors?.some((a) => value(a) !== '');
  return own ? '' : (globals[name] ?? '');
}

/** The secrets offered for field f: only those of its secretHost when it has one. */
export function secretChoices(f: SettingField, secrets: SecretInfo[]): SecretInfo[] {
  return f.secretHost ? secrets.filter((s) => s.host === f.secretHost) : secrets;
}
