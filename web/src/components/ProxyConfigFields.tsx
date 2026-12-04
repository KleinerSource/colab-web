import React from 'react';
import { ChevronDown, ChevronUp, Globe, Loader2, Wifi } from 'lucide-react';
import {
  buildProxyConfig,
  parseProxyConfig,
  tryParsePastedProxyInput,
  type ProxyDraft,
  type ProxyType,
} from '../utils/proxy';

export interface ProxyConfigFieldsProps {
  draft: ProxyDraft;
  onDraftChange: React.Dispatch<React.SetStateAction<ProxyDraft>>;
  noProxy?: string;
  onNoProxyChange?: (value: string) => void;
  advancedOpen: boolean;
  onAdvancedOpenChange: React.Dispatch<React.SetStateAction<boolean>>;
  validationError?: string;
  onClearFeedback?: () => void;
  testResult?: { ok: boolean; msg: string } | null;
  title?: string;
  noneLabel?: string;
  noneDescription?: string;
  onTest?: () => void;
  testing?: boolean;
  testLabel?: string;
  testButtonVariant?: 'link' | 'pill';
  syncNoteSocksAllProxy?: boolean;
}

export const ProxyConfigFields: React.FC<ProxyConfigFieldsProps> = ({
  draft,
  onDraftChange,
  noProxy = '',
  onNoProxyChange,
  advancedOpen,
  onAdvancedOpenChange,
  validationError,
  onClearFeedback,
  testResult,
  title = '子进程代理配置',
  noneLabel = '不使用代理（直连 / 系统默认）',
  noneDescription = '未启用独立代理，子进程与 Telegram 通知将直连或沿用系统环境变量。',
  onTest,
  testing = false,
  testLabel = '测试代理连通性',
  testButtonVariant = 'pill',
  syncNoteSocksAllProxy = false,
}) => {
  const preview = draft.mode === 'structured' && draft.type !== 'none' ? buildProxyConfig(draft) : null;
  const isSocks = draft.type === 'socks5' || draft.type === 'socks5h';

  return (
    <div className="space-y-2.5">
      <div className="flex items-center justify-between gap-2">
        <span className="font-semibold flex items-center gap-1.5">
          <Globe className="w-3.5 h-3.5 text-sky-400" /> {title}
        </span>
        {onTest && (
          testButtonVariant === 'pill' ? (
            <button
              type="button"
              onClick={onTest}
              disabled={testing}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-sky-500/40 bg-sky-500/10 text-sky-600 dark:text-sky-400 text-[11px] font-medium hover:bg-sky-500/20 cursor-pointer disabled:opacity-50"
            >
              {testing ? <Loader2 className="w-3 h-3 animate-spin" /> : <Wifi className="w-3 h-3" />}
              {testLabel}
            </button>
          ) : (
            <button
              type="button"
              onClick={onTest}
              disabled={testing}
              className="text-amber-500 hover:underline cursor-pointer disabled:opacity-50"
            >
              {testing ? '测试中...' : testLabel}
            </button>
          )
        )}
      </div>

      {draft.mode === 'structured' ? (
        <div className="space-y-2">
          <div className="grid grid-cols-1 sm:grid-cols-12 gap-2">
            <div className={draft.type === 'none' ? 'sm:col-span-5' : 'sm:col-span-4'}>
              <label className="block text-slate-500 mb-1">代理类型</label>
              <select
                value={draft.type}
                onChange={(e) => {
                  const nextType = e.target.value as ProxyType;
                  onClearFeedback?.();
                  onDraftChange((prev) => ({
                    ...prev,
                    type: nextType,
                    host: nextType !== 'none' && !prev.host.trim() ? '127.0.0.1' : prev.host,
                  }));
                }}
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2"
              >
                <option value="none">{noneLabel}</option>
                <option value="http">HTTP (http://)</option>
                <option value="https">HTTPS (https://)</option>
                <option value="socks5">SOCKS5 (socks5://)</option>
                <option value="socks5h">SOCKS5H (socks5h://)</option>
              </select>
            </div>

            {draft.type !== 'none' ? (
              <>
                <div className="sm:col-span-5">
                  <label className="block text-slate-500 mb-1">IP / 域名</label>
                  <input
                    value={draft.host}
                    onChange={(e) => {
                      const val = e.target.value;
                      onClearFeedback?.();
                      const pasted = tryParsePastedProxyInput(val);
                      if (pasted) {
                        onDraftChange((prev) => ({
                          ...prev,
                          type: pasted.type ?? prev.type,
                          host: pasted.host ?? prev.host,
                          port: pasted.port ?? prev.port,
                          username: pasted.username ?? prev.username,
                          password: pasted.password ?? prev.password,
                        }));
                        return;
                      }
                      onDraftChange((prev) => ({ ...prev, host: val }));
                    }}
                    placeholder="127.0.0.1"
                    className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                  />
                </div>
                <div className="sm:col-span-3">
                  <label className="block text-slate-500 mb-1">端口</label>
                  <input
                    type="text"
                    inputMode="numeric"
                    maxLength={5}
                    value={draft.port}
                    onChange={(e) => {
                      const digits = e.target.value.replace(/\D/g, '');
                      onClearFeedback?.();
                      onDraftChange((prev) => ({ ...prev, port: digits }));
                    }}
                    placeholder="7890"
                    className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 font-mono"
                  />
                </div>
              </>
            ) : (
              <div className="sm:col-span-7 flex items-end pb-2 text-[11px] text-slate-500 dark:text-slate-400">
                {noneDescription}
              </div>
            )}
          </div>

          {preview && preview.maskedPreview && (
            <div className="text-[11px] text-slate-500 dark:text-slate-400 flex flex-wrap items-center gap-1.5">
              <span>生效地址:</span>
              <code className="font-mono text-sky-600 dark:text-sky-400 bg-sky-500/10 px-1.5 py-0.5 rounded">
                {preview.maskedPreview}
              </code>
              <span>
                （同步写入 HTTP_PROXY / HTTPS_PROXY{syncNoteSocksAllProxy && isSocks ? ' / ALL_PROXY' : ''}）
              </span>
            </div>
          )}
        </div>
      ) : null}

      {validationError && (
        <div className="rounded-xl border border-rose-500/40 bg-rose-500/10 p-2 text-[11px] text-rose-600 dark:text-rose-300">
          {validationError}
        </div>
      )}

      {testResult && (
        <div
          className={`rounded-xl border p-2 text-[11px] font-mono ${
            testResult.ok
              ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
              : 'border-rose-500/40 bg-rose-500/10 text-rose-600 dark:text-rose-300'
          }`}
        >
          {testResult.msg}
        </div>
      )}

      <div>
        <button
          type="button"
          onClick={() => onAdvancedOpenChange((v) => !v)}
          className="inline-flex items-center gap-1 text-slate-500 hover:text-slate-800 dark:text-slate-400 dark:hover:text-slate-200 cursor-pointer"
        >
          {advancedOpen ? <ChevronUp className="w-3.5 h-3.5" /> : <ChevronDown className="w-3.5 h-3.5" />}
          高级选项（鉴权 / NO_PROXY / 分别设置）
        </button>

        {advancedOpen && (
          <div className="mt-2 p-3 rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 space-y-2.5">
            <label className="inline-flex items-center gap-2 cursor-pointer">
              <input
                type="checkbox"
                checked={draft.mode === 'custom'}
                onChange={(e) => {
                  const useCustom = e.target.checked;
                  onClearFeedback?.();
                  if (useCustom) {
                    const built = buildProxyConfig(draft);
                    onDraftChange((prev) => ({
                      ...prev,
                      mode: 'custom',
                      customHttpProxy: prev.customHttpProxy || built.http_proxy,
                      customHttpsProxy: prev.customHttpsProxy || built.https_proxy,
                    }));
                  } else {
                    const reparsed = parseProxyConfig(draft.customHttpProxy, draft.customHttpsProxy);
                    onDraftChange({
                      ...reparsed.draft,
                      mode: 'structured',
                    });
                  }
                }}
                className="h-4 w-4 accent-amber-500 rounded cursor-pointer"
              />
              <span>分别手动填写 HTTP_PROXY 与 HTTPS_PROXY</span>
            </label>

            {draft.mode === 'structured' && draft.type !== 'none' && (
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <div>
                  <label className="block text-slate-500 mb-1">用户名 (可选)</label>
                  <input
                    value={draft.username}
                    onChange={(e) => {
                      onClearFeedback?.();
                      onDraftChange((prev) => ({ ...prev, username: e.target.value }));
                    }}
                    placeholder="proxy user"
                    className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono"
                  />
                </div>
                <div>
                  <label className="block text-slate-500 mb-1">密码 (可选)</label>
                  <input
                    type="password"
                    value={draft.password}
                    onChange={(e) => {
                      onClearFeedback?.();
                      onDraftChange((prev) => ({ ...prev, password: e.target.value }));
                    }}
                    placeholder="proxy password"
                    className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono"
                  />
                </div>
              </div>
            )}

            {draft.mode === 'custom' && (
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <div>
                  <label className="block text-slate-500 mb-1">HTTP_PROXY</label>
                  <input
                    value={draft.customHttpProxy}
                    onChange={(e) => {
                      onClearFeedback?.();
                      onDraftChange((prev) => ({ ...prev, customHttpProxy: e.target.value }));
                    }}
                    placeholder="http://127.0.0.1:7890"
                    className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono"
                  />
                </div>
                <div>
                  <label className="block text-slate-500 mb-1">HTTPS_PROXY</label>
                  <input
                    value={draft.customHttpsProxy}
                    onChange={(e) => {
                      onClearFeedback?.();
                      onDraftChange((prev) => ({ ...prev, customHttpsProxy: e.target.value }));
                    }}
                    placeholder="http://127.0.0.1:7890"
                    className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono"
                  />
                </div>
              </div>
            )}

            {onNoProxyChange && (
              <div>
                <label className="block text-slate-500 mb-1">NO_PROXY 忽略列表 (可选)</label>
                <input
                  value={noProxy}
                  onChange={(e) => onNoProxyChange(e.target.value)}
                  placeholder="例如：localhost,127.0.0.1,::1"
                  className="w-full rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 font-mono"
                />
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
};
