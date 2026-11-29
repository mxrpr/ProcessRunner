import { RunnerType } from '../editor/runner-types';

/** Help text of an element type (facts from README "Elements" and "Parameters"); the inputs and outputs are
 * listed from RUNNER_TYPES. */
export interface ElementHelp {
  does: string;
  rules: string[];
}

const CONDITION =
  'Condition: <operand> <op> <operand>, op one of == != < > <= >= contains, with spaces around it. ${key} in an ' +
  'operand is a data value; an unknown key fails the run. Both sides are compared as numbers when both parse ' +
  'as numbers. Use "" for an empty string.';
const KV =
  'kv:<name> is the value of the line <name>=value in the text (not written when there is none); kv:* saves ' +
  'every key=value line (key a valid data key) under its own name. A mapped output wins over a kv:* line with ' +
  'the same key.';
const PARAMETERS =
  'Its outputs are the process parameters: data keys the process expects (key = name). They are a note for ' +
  'whoever calls the process, the engine ignores them; a Call process or For each that names this process ' +
  'offers them as names.';
const CALLEE =
  'Choose the process to call; the editor offers its parameters and return values as names for new inputs and outputs.';

/** Typed by RunnerType, so the build fails until a new element type has its help. */
export const ELEMENT_HELP: Record<RunnerType, ElementHelp> = {
  start: { does: 'Where a run begins.', rules: [PARAMETERS] },
  timer_start: {
    does: 'Starts the process on a schedule.',
    rules: [
      'Schedule: an interval of at least 30s (10m, 1h, 2h30m), or a 5-field cron expression in server time: ' +
        'minute hour day month weekday, e.g. */15 * * * * or 0 8 * * 1-5. It is checked on save.',
      'It runs only when Process settings → Timer → Enable schedule is on. A scheduled run has the current role ' +
        'of the user who last saved the process.',
      PARAMETERS,
    ],
  },
  webhook_start: {
    does: 'Starts the process when its webhook URL gets an HTTP POST from another system.',
    rules: [
      'Create the URL and turn it on in Process settings → Webhook. The server shows the URL only once. A run has the current role of the user who last saved the process.',
      'Outputs from that request: body (the first 64 KiB as text), method, json:<path> (from a JSON body of up ' +
        'to 1 MiB), header:<Name> (several values joined with ", ") and query:<name> (a URL parameter).',
      'An output the request does not have is not written, so its data key keeps its old value.',
      'Run by hand or through Call process, a webhook start writes nothing.',
    ],
  },
  stop: {
    does: 'Where a run ends.',
    rules: [
      'Its inputs are the return values, each from a data key. They are a note for whoever calls the process: ' +
        'the engine ignores them, and a missing one does not fail the run.',
    ],
  },
  if: {
    does: 'Branches on a condition such as ${usage} > 80: two flows, the true target and an Else.',
    rules: [CONDITION],
  },
  else: {
    does: 'The other branch of an If. With a condition it is an else-if with two flows like If; without one a plain else with one flow.',
    rules: [CONDITION],
  },
  switch: {
    does: 'Multi-way branch: takes the first outgoing flow whose condition is true, else the default flow.',
    rules: [
      'Select an arrow leaving the switch to edit its condition (same syntax as If), its order and whether it is ' +
        'the default. Conditions are checked by order (a whole number, unset is 0; equal orders in drawing order); ' +
        'evaluation stops at the first true one.',
      'Checked on save: at least 2 outgoing flows, exactly one of them the default, every other flow has a ' +
        'condition, the default has none.',
      'Its Map data dialog is read-only: it shows the data keys the conditions read.',
    ],
  },
  send_mail: {
    does: 'Sends an email through SMTP (Process settings → SMTP, else the global settings).',
    rules: ['status is "sent".'],
  },
  run_bash_ps: {
    does: 'Runs a bash or PowerShell script. Admin only: editors cannot save or run a process with a script.',
    rules: [
      'The script gets every data value and every mapped input as environment variables RUNNER_<NAME> (name ' +
        'upper-cased, other characters turned into _), never pasted into the script text. The script is used as ' +
        'written (${...} is left to the shell).',
      'Shell: bash (default) or pwsh. Timeout: default 30 s, max 3600. A non-zero exit code is not an error; a ' +
        'timeout is. stdout and stderr are kept up to 64 KiB each.',
      KV,
      'The data of a process that reaches a script step is admin only.',
    ],
  },
  call_process: {
    does: 'Runs the current version of another process inline, on that process’s own data.',
    rules: [
      CALLEE,
      'Its inputs are written into the called process’s data before the call (input name = callee key). After ' +
        'the called process finished without error, each mapped output (output name = callee key) is copied back. ' +
        'A missing data key fails the step. A failing called process fails the run. Calls nest at most 10 deep.',
    ],
  },
  for_each: {
    does: 'Runs another process once per item of a list (JSON array, lines or commas), each time like Call process.',
    rules: [
      CALLEE,
      'Before each iteration the extra inputs, the item (Callee key of the item, default item) and its index ' +
        '(Callee key of the index, default index, 0 = first) are written into the callee’s data.',
      'Separator auto (or empty): the elements of a JSON array, else lines when the text has a newline, else ' +
        'commas; any other separator splits on exactly that text. Items are trimmed, empty ones dropped. More ' +
        'items than Max items (default 100, max 1000) fails the step.',
      'collect:<key> collects the callee’s value of key after each iteration, as a JSON array. The other outputs ' +
        'are copied back after the last one. With no items nothing runs and count is 0.',
    ],
  },
  receive_mail: {
    does: 'Waits for a matching unread email in an IMAP inbox (Process settings → IMAP, else the global settings).',
    rules: [
      'Each poll searches INBOX for unread mail matching the From and Subject "contains" filters, takes the ' +
        'oldest match and marks it read. No match before the timeout (default 300 s, max 3600) fails the step; ' +
        'poll every 10 s by default, at least 2.',
      'from is the address, body the text part (first 64 KiB), date RFC 3339 in UTC.',
    ],
  },
  ai_prompt: {
    does: 'Sends a prompt to Claude or to an OpenAI-compatible model (Process settings → AI, else the global settings).',
    rules: [
      'reply is the first 64 KiB of the answer. Timeout: default 120 s, max 3600.',
      KV.replace('the text', 'the reply'),
    ],
  },
  http_request: {
    does: 'Calls an HTTP API.',
    rules: [
      'method: GET (default), POST, PUT, PATCH, DELETE or HEAD; url: http or https; headers: one Name: value per ' +
        'line. A URL on an internal address needs an entry in the outbound allow-list.',
      'A non-2xx status is a result, not an error: map status and branch on it. A network error or the timeout ' +
        '(default 30 s, max 300) fails the step. body keeps the first 64 KiB.',
      'json:<path> picks a value from the response JSON: keys and array indexes separated by dots (items.0.id). ' +
        'header:<Name> is a response header. Such an output that is not in the response is not written, so check ' +
        'status first.',
      'Auth secret: a secret sent in the auth header (default Authorization, prefix "Bearer "); it is bound to the ' +
        'URL’s origin.',
    ],
  },
  set_data: {
    does: 'Sets data values from text, other data values or calculations.',
    rules: [
      'Each row is written to the data key of its name, top to bottom, so a row sees the values of the rows above it.',
      'A row is a value (text with ${key}), a copy of a data key, or a calculation: numbers and ${key} values with ' +
        '+ - * / %, parentheses and unary minus, e.g. (${a} + 2) * -${b}. A value that is not a number, an unknown ' +
        'key or a division by zero fails the step, and nothing is written. Results have up to 10 decimal places.',
    ],
  },
  transform: {
    does: 'Changes the input value and returns result: json, regex, split, replace, upper, lower, trim or length.',
    rules: [
      'The args are used as written (no ${key}). json: the arg is a path as for HTTP request; regex: a Go (RE2) ' +
        'pattern, the result is the first group or the whole match; split: on the arg, the part at the index of ' +
        'arg 2 (0 = first); replace: every arg with arg 2 (empty = remove); trim: white space at both ends; ' +
        'length: in characters.',
      'No match, a missing JSON key and an index out of range fail the step.',
    ],
  },
  wait: {
    does: 'Pauses the run for a number of seconds or until a time of day, at most 1 hour.',
    rules: [
      'Set exactly one: seconds (a whole number from 0 to 3600) or until HH:MM in server time (the next time the ' +
        'clock shows it, at most 3600 s away). Longer waits fail the step.',
      'waitedSec is the number of seconds waited.',
    ],
  },
};
