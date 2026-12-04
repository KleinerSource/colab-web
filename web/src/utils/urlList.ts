export interface ParsedUrlLine {
  url: string;
  file_name?: string;
}

export interface ParsedUrlListResult {
  valid: ParsedUrlLine[];
  invalid: string[];
  truncated: number;
}

const HTTP_URL_RE = /^https?:\/\/[^\s]+$/i;

export function parseUrlLines(raw: string, maxItems = 50): ParsedUrlListResult {
  const lines = raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0 && !line.startsWith('#'));

  const valid: ParsedUrlLine[] = [];
  const invalid: string[] = [];

  for (const line of lines) {
    const sep = line.indexOf('|');
    const url = (sep >= 0 ? line.slice(0, sep) : line).trim();
    const fileName = sep >= 0 ? line.slice(sep + 1).trim() : '';

    if (!HTTP_URL_RE.test(url)) {
      invalid.push(line);
      continue;
    }

    valid.push(fileName ? { url, file_name: fileName } : { url });
  }

  const truncated = valid.length > maxItems ? valid.length - maxItems : 0;
  return {
    valid: valid.slice(0, maxItems),
    invalid,
    truncated,
  };
}
