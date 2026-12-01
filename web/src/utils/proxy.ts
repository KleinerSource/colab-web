export type ProxyType = 'none' | 'http' | 'https' | 'socks5' | 'socks5h';

export interface ProxyDraft {
  mode: 'structured' | 'custom';
  type: ProxyType;
  host: string;
  port: string;
  username: string;
  password: string;
  customHttpProxy: string;
  customHttpsProxy: string;
}

export interface BuiltProxyConfig {
  http_proxy: string;
  https_proxy: string;
  preview: string;
  maskedPreview: string;
  error?: string;
}

const SUPPORTED_SCHEMES = ['http', 'https', 'socks5', 'socks5h'] as const;

export function createEmptyProxyDraft(): ProxyDraft {
  return {
    mode: 'structured',
    type: 'none',
    host: '',
    port: '',
    username: '',
    password: '',
    customHttpProxy: '',
    customHttpsProxy: '',
  };
}

function isSupportedScheme(scheme: string): scheme is Exclude<ProxyType, 'none'> {
  return (SUPPORTED_SCHEMES as readonly string[]).includes(scheme);
}

/**
 * Extracts explicit port from raw URL authority so default ports like :80 or :443
 * are preserved (standard JS `URL.port` strips default ports for http/https).
 */
function extractExplicitPort(raw: string): string {
  const schemeIdx = raw.indexOf('://');
  if (schemeIdx < 0) return '';
  let authority = raw.slice(schemeIdx + 3);
  const slashIdx = authority.search(/[/?#]/);
  if (slashIdx >= 0) {
    authority = authority.slice(0, slashIdx);
  }
  const atIdx = authority.lastIndexOf('@');
  if (atIdx >= 0) {
    authority = authority.slice(atIdx + 1);
  }
  if (authority.startsWith('[')) {
    const closeIdx = authority.indexOf(']');
    if (closeIdx >= 0 && authority.slice(closeIdx + 1).startsWith(':')) {
      return authority.slice(closeIdx + 2);
    }
    return '';
  }
  const colonIdx = authority.lastIndexOf(':');
  if (colonIdx >= 0) {
    return authority.slice(colonIdx + 1);
  }
  return '';
}

function safeDecodeURIComponent(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

interface ParsedProxyParts {
  type: Exclude<ProxyType, 'none'>;
  host: string;
  port: string;
  username: string;
  password: string;
}

function parseSingleProxyUrl(raw: string): ParsedProxyParts | null {
  const s = raw.trim();
  if (!s || /\s/.test(s)) return null;

  let u: URL;
  try {
    u = new URL(s);
  } catch {
    return null;
  }

  const scheme = u.protocol.replace(/:$/, '').toLowerCase();
  if (!isSupportedScheme(scheme)) return null;
  if (!u.hostname) return null;
  if ((u.pathname && u.pathname !== '/') || u.search || u.hash) return null;

  const explicitPort = extractExplicitPort(s);
  const port = explicitPort || u.port;
  if (port) {
    if (!/^\d+$/.test(port)) return null;
    const portNum = Number(port);
    if (portNum < 1 || portNum > 65535) return null;
  }

  let host = u.hostname;
  if (host.startsWith('[') && host.endsWith(']')) {
    host = host.slice(1, -1);
  }

  return {
    type: scheme,
    host,
    port,
    username: u.username ? safeDecodeURIComponent(u.username) : '',
    password: u.password ? safeDecodeURIComponent(u.password) : '',
  };
}

function validateRawProxyUrl(raw: string, label: string): string | undefined {
  const s = raw.trim();
  if (!s) return undefined;
  if (/\s/.test(s)) {
    return `${label} 地址不能包含空格或换行`;
  }
  let u: URL;
  try {
    u = new URL(s);
  } catch {
    return `${label} 格式无效，请填写完整代理地址（如 http://127.0.0.1:7890）`;
  }
  const scheme = u.protocol.replace(/:$/, '').toLowerCase();
  if (!isSupportedScheme(scheme)) {
    return `${label} 类型仅支持 http、https、socks5 或 socks5h`;
  }
  if (!u.hostname) {
    return `${label} 缺少服务器 IP 或域名`;
  }
  const port = extractExplicitPort(s) || u.port;
  if (port) {
    if (!/^\d+$/.test(port) || Number(port) < 1 || Number(port) > 65535) {
      return `${label} 端口必须为 1-65535 之间的整数`;
    }
  }
  if ((u.pathname && u.pathname !== '/') || u.search || u.hash) {
    return `${label} 不应包含路径、查询参数或锚点`;
  }
  return undefined;
}

function maskProxyUrl(raw: string): string {
  const parsed = parseSingleProxyUrl(raw);
  if (!parsed) return raw;
  const formattedHost = parsed.host.includes(':') ? `[${parsed.host}]` : parsed.host;
  const portPart = parsed.port ? `:${parsed.port}` : '';
  if (!parsed.username) {
    return `${parsed.type}://${formattedHost}${portPart}`;
  }
  const auth = parsed.password ? `${parsed.username}:****@` : `${parsed.username}@`;
  return `${parsed.type}://${auth}${formattedHost}${portPart}`;
}

export function parseProxyConfig(
  httpProxy: string,
  httpsProxy: string
): { draft: ProxyDraft; shouldOpenAdvanced: boolean } {
  const http = (httpProxy || '').trim();
  const https = (httpsProxy || '').trim();

  if (!http && !https) {
    return { draft: createEmptyProxyDraft(), shouldOpenAdvanced: false };
  }

  if (http && https && http !== https) {
    const prefill = parseSingleProxyUrl(https) || parseSingleProxyUrl(http);
    return {
      draft: {
        mode: 'custom',
        type: prefill?.type || 'http',
        host: prefill?.host || '',
        port: prefill?.port || '',
        username: prefill?.username || '',
        password: prefill?.password || '',
        customHttpProxy: http,
        customHttpsProxy: https,
      },
      shouldOpenAdvanced: true,
    };
  }

  const single = https || http;
  const parsed = parseSingleProxyUrl(single);
  if (!parsed || !parsed.port) {
    return {
      draft: {
        mode: 'custom',
        type: parsed?.type || 'http',
        host: parsed?.host || '',
        port: parsed?.port || '',
        username: parsed?.username || '',
        password: parsed?.password || '',
        customHttpProxy: http,
        customHttpsProxy: https,
      },
      shouldOpenAdvanced: true,
    };
  }

  return {
    draft: {
      mode: 'structured',
      type: parsed.type,
      host: parsed.host,
      port: parsed.port,
      username: parsed.username,
      password: parsed.password,
      customHttpProxy: http,
      customHttpsProxy: https,
    },
    shouldOpenAdvanced: Boolean(parsed.username || parsed.password),
  };
}

export function buildProxyConfig(draft: ProxyDraft): BuiltProxyConfig {
  if (draft.mode === 'custom') {
    const http = draft.customHttpProxy.trim();
    const https = draft.customHttpsProxy.trim();
    const httpErr = validateRawProxyUrl(http, 'HTTP_PROXY');
    if (httpErr) {
      return { http_proxy: http, https_proxy: https, preview: '', maskedPreview: '', error: httpErr };
    }
    const httpsErr = validateRawProxyUrl(https, 'HTTPS_PROXY');
    if (httpsErr) {
      return { http_proxy: http, https_proxy: https, preview: '', maskedPreview: '', error: httpsErr };
    }
    const primary = https || http;
    return {
      http_proxy: http,
      https_proxy: https,
      preview: primary,
      maskedPreview: primary ? maskProxyUrl(primary) : '',
    };
  }

  if (draft.type === 'none') {
    return {
      http_proxy: '',
      https_proxy: '',
      preview: '',
      maskedPreview: '',
    };
  }

  let host = draft.host.trim();
  if (!host) {
    return {
      http_proxy: '',
      https_proxy: '',
      preview: '',
      maskedPreview: '',
      error: '请填写代理服务器 IP 或域名（例如 127.0.0.1）',
    };
  }
  if (/[\s/@?#]/.test(host)) {
    return {
      http_proxy: '',
      https_proxy: '',
      preview: '',
      maskedPreview: '',
      error: '代理 IP/域名 格式无效，请仅填写主机地址，不要包含协议或路径',
    };
  }
  if (host.startsWith('[') && host.endsWith(']')) {
    host = host.slice(1, -1);
  }
  const formattedHost = host.includes(':') ? `[${host}]` : host;

  const port = draft.port.trim();
  if (!port) {
    return {
      http_proxy: '',
      https_proxy: '',
      preview: '',
      maskedPreview: '',
      error: '请填写代理端口号（例如 7890）',
    };
  }
  if (!/^\d+$/.test(port)) {
    return {
      http_proxy: '',
      https_proxy: '',
      preview: '',
      maskedPreview: '',
      error: '代理端口必须为 1-65535 之间的数字',
    };
  }
  const portNum = Number(port);
  if (portNum < 1 || portNum > 65535) {
    return {
      http_proxy: '',
      https_proxy: '',
      preview: '',
      maskedPreview: '',
      error: '代理端口范围为 1-65535',
    };
  }

  const user = draft.username.trim();
  const pass = draft.password;
  if (!user && pass) {
    return {
      http_proxy: '',
      https_proxy: '',
      preview: '',
      maskedPreview: '',
      error: '填写代理密码时请同时填写用户名',
    };
  }

  const auth = user
    ? `${encodeURIComponent(user)}${pass ? `:${encodeURIComponent(pass)}` : ''}@`
    : '';
  const maskedAuth = user ? `${user}${pass ? ':****' : ''}@` : '';

  const proxyUrl = `${draft.type}://${auth}${formattedHost}:${portNum}`;
  const maskedPreview = `${draft.type}://${maskedAuth}${formattedHost}:${portNum}`;

  return {
    http_proxy: proxyUrl,
    https_proxy: proxyUrl,
    preview: proxyUrl,
    maskedPreview,
  };
}

/**
 * Parses pasted full URLs (`http://127.0.0.1:7890`, `socks5://127.0.0.1:1080`)
 * or `host:port` strings (`127.0.0.1:7890`, `[::1]:7890`) into structured fields.
 * Bare IPv6 literals like `::1` are left untouched.
 */
export function tryParsePastedProxyInput(
  raw: string
): Partial<Pick<ProxyDraft, 'type' | 'host' | 'port' | 'username' | 'password'>> | null {
  const s = raw.trim();
  if (!s || /\s/.test(s)) return null;

  if (s.includes('://')) {
    const parsed = parseSingleProxyUrl(s);
    if (!parsed) return null;
    return {
      type: parsed.type,
      host: parsed.host,
      port: parsed.port,
      username: parsed.username,
      password: parsed.password,
    };
  }

  const bracketMatch = s.match(/^\[([^\]]+)\]:(\d{1,5})$/);
  if (bracketMatch) {
    const portNum = Number(bracketMatch[2]);
    if (portNum >= 1 && portNum <= 65535) {
      return { host: bracketMatch[1], port: String(portNum) };
    }
    return null;
  }

  const hostPortMatch = s.match(/^([^:\s/]+):(\d{1,5})$/);
  if (hostPortMatch) {
    const portNum = Number(hostPortMatch[2]);
    if (portNum >= 1 && portNum <= 65535) {
      return { host: hostPortMatch[1], port: String(portNum) };
    }
  }

  return null;
}
