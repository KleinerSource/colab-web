import React, { useEffect, useState } from 'react';
import {
  CheckCircle2,
  Copy,
  ExternalLink,
  FileJson,
  KeyRound,
  Loader2,
  ShieldCheck,
  Upload,
  X,
} from 'lucide-react';
import { api } from '../api/client';
import type { AccountColor, AccountSummary } from '../types';
import {
  buildProxyConfig,
  createEmptyProxyDraft,
  parseProxyConfig,
  type ProxyDraft,
} from '../utils/proxy';
import { AccountColorPicker } from './AccountBadge';
import { ProxyConfigFields } from './ProxyConfigFields';
import { useToast } from './Toast';

export interface AccountAuthFormProps {
  reauthAccount?: AccountSummary | null;
  onCancel?: () => void;
  onSaved: (acc: AccountSummary) => void;
  compact?: boolean;
  defaultSetAsDefault?: boolean;
  cancelLabel?: string;
  submitLabelOverride?: string;
}

export const AccountAuthForm: React.FC<AccountAuthFormProps> = ({
  reauthAccount,
  onCancel,
  onSaved,
  compact = false,
  defaultSetAsDefault = false,
  cancelLabel = '取消',
  submitLabelOverride,
}) => {
  const { pushToast } = useToast();
  const isReauth = Boolean(reauthAccount);

  const [mode, setMode] = useState<'oauth' | 'adc'>('oauth');
  const [name, setName] = useState('');
  const [color, setColor] = useState<AccountColor>('sky');
  const [proxyDraft, setProxyDraft] = useState<ProxyDraft>(() => createEmptyProxyDraft());
  const [noProxy, setNoProxy] = useState('');
  const [proxyAdvancedOpen, setProxyAdvancedOpen] = useState(false);
  const [proxyValidationErr, setProxyValidationErr] = useState('');
  const [setDefault, setSetDefault] = useState(defaultSetAsDefault);

  // OAuth flow state
  const [flowId, setFlowId] = useState('');
  const [authUrl, setAuthUrl] = useState('');
  const [authCode, setAuthCode] = useState('');
  const [startingOAuth, setStartingOAuth] = useState(false);
  const [exchanging, setExchanging] = useState(false);

  // ADC JSON import state
  const [adcInputType, setAdcInputType] = useState<'json' | 'path'>('json');
  const [credentialsJSON, setCredentialsJSON] = useState('');
  const [credentialsPath, setCredentialsPath] = useState('');
  const [emailHint, setEmailHint] = useState('');
  const [creatingADC, setCreatingADC] = useState(false);

  useEffect(() => {
    if (reauthAccount) {
      setMode('oauth');
      setName(reauthAccount.name);
      setColor((reauthAccount.color as AccountColor) || 'sky');
      const parsed = parseProxyConfig(reauthAccount.http_proxy || '', reauthAccount.https_proxy || '');
      setProxyDraft(parsed.draft);
      setNoProxy(reauthAccount.no_proxy || '');
      setProxyAdvancedOpen(false);
      setProxyValidationErr('');
    } else {
      setMode('oauth');
      setName('');
      setColor('sky');
      setProxyDraft(createEmptyProxyDraft());
      setNoProxy('');
      setProxyAdvancedOpen(false);
      setProxyValidationErr('');
      setSetDefault(defaultSetAsDefault);
      setCredentialsJSON('');
      setCredentialsPath('');
      setEmailHint('');
    }
    setFlowId('');
    setAuthUrl('');
    setAuthCode('');
  }, [reauthAccount, defaultSetAsDefault]);

  const resolveProxyPayload = () => {
    const built = buildProxyConfig(proxyDraft);
    if (built.error) {
      setProxyValidationErr(built.error);
      pushToast({ type: 'error', title: '代理配置不完整', detail: built.error });
      return null;
    }
    setProxyValidationErr('');
    return {
      http_proxy: built.http_proxy || undefined,
      https_proxy: built.https_proxy || undefined,
      no_proxy: noProxy.trim() || undefined,
    };
  };

  const handleStartOAuth = async () => {
    const proxyPayload = resolveProxyPayload();
    if (!proxyPayload) return;
    setStartingOAuth(true);
    try {
      const res = await api.startAccountOAuth({
        account_id: reauthAccount?.id,
        http_proxy: proxyPayload.http_proxy,
        https_proxy: proxyPayload.https_proxy,
      });
      setFlowId(res.flow_id);
      setAuthUrl(res.auth_url);
      pushToast({ type: 'info', title: '已生成 Google 授权链接' });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '生成授权链接失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setStartingOAuth(false);
    }
  };

  const handleExchangeOAuth = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!flowId) {
      pushToast({ type: 'info', title: '请先点击「生成 Google 授权链接」' });
      return;
    }
    if (!authCode.trim()) {
      pushToast({ type: 'info', title: '请粘贴 Google 返回的授权码' });
      return;
    }
    let proxyPayload: { http_proxy?: string; https_proxy?: string; no_proxy?: string } = {};
    if (!isReauth) {
      const resolved = resolveProxyPayload();
      if (!resolved) return;
      proxyPayload = resolved;
    }
    setExchanging(true);
    try {
      const res = await api.exchangeAccountOAuth({
        flow_id: flowId,
        code: authCode.trim(),
        account_id: reauthAccount?.id,
        name: isReauth ? undefined : name.trim() || undefined,
        color: isReauth ? undefined : color,
        http_proxy: isReauth ? undefined : proxyPayload.http_proxy,
        https_proxy: isReauth ? undefined : proxyPayload.https_proxy,
        no_proxy: isReauth ? undefined : proxyPayload.no_proxy,
        set_default: isReauth ? undefined : setDefault,
      });
      pushToast({
        type: 'success',
        title: isReauth ? '账号重新授权成功' : '已添加 Colab 账号',
        detail: res.oauth.email ? `${res.account.name} (${res.oauth.email})` : res.account.name,
      });
      onSaved(res.account);
    } catch (err) {
      pushToast({
        type: 'error',
        title: isReauth ? '重新授权失败' : '添加账号失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setExchanging(false);
    }
  };

  const handleADCFilePick = async (file: File | undefined) => {
    if (!file) return;
    try {
      const text = await file.text();
      setCredentialsJSON(text);
      setAdcInputType('json');
      pushToast({ type: 'info', title: `已读取 ${file.name}` });
    } catch {
      pushToast({ type: 'error', title: '读取 JSON 文件失败' });
    }
  };

  const handleCreateADC = async (e: React.FormEvent) => {
    e.preventDefault();
    if (adcInputType === 'json' && !credentialsJSON.trim()) {
      pushToast({ type: 'info', title: '请上传或粘贴 ADC / Service Account JSON' });
      return;
    }
    if (adcInputType === 'path' && !credentialsPath.trim()) {
      pushToast({ type: 'info', title: '请填写服务端本地凭据 JSON 文件路径' });
      return;
    }
    const proxyPayload = resolveProxyPayload();
    if (!proxyPayload) return;
    setCreatingADC(true);
    try {
      const res = await api.createAccount({
        name: name.trim() || emailHint.trim() || 'ADC 账号',
        color,
        auth_type: 'adc_file',
        credentials_json: adcInputType === 'json' ? credentialsJSON.trim() : undefined,
        credentials_path: adcInputType === 'path' ? credentialsPath.trim() : undefined,
        email: emailHint.trim() || undefined,
        http_proxy: proxyPayload.http_proxy,
        https_proxy: proxyPayload.https_proxy,
        no_proxy: proxyPayload.no_proxy,
        set_default: setDefault,
      });
      pushToast({
        type: 'success',
        title: '已添加 ADC 账号',
        detail: res.account.email ? `${res.account.name} (${res.account.email})` : res.account.name,
      });
      onSaved(res.account);
    } catch (err) {
      pushToast({
        type: 'error',
        title: '添加 ADC 账号失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setCreatingADC(false);
    }
  };

  return (
    <div className={compact ? 'space-y-3' : 'space-y-4'}>
      {!isReauth && (
        <div className="grid grid-cols-2 gap-2 p-1 rounded-xl bg-slate-100 dark:bg-slate-950 border border-slate-200 dark:border-slate-800">
          <button
            type="button"
            onClick={() => setMode('oauth')}
            className={`py-2 px-3 rounded-lg text-xs font-semibold flex items-center justify-center gap-1.5 cursor-pointer transition-colors ${
              mode === 'oauth'
                ? 'bg-white dark:bg-slate-800 text-amber-500 shadow-xs'
                : 'text-slate-500 dark:text-slate-400'
            }`}
          >
            <ShieldCheck className="w-4 h-4" />
            Google 引导登录 (推荐)
          </button>
          <button
            type="button"
            onClick={() => setMode('adc')}
            className={`py-2 px-3 rounded-lg text-xs font-semibold flex items-center justify-center gap-1.5 cursor-pointer transition-colors ${
              mode === 'adc'
                ? 'bg-white dark:bg-slate-800 text-amber-500 shadow-xs'
                : 'text-slate-500 dark:text-slate-400'
            }`}
          >
            <FileJson className="w-4 h-4" />
            导入 ADC / SA 凭据
          </button>
        </div>
      )}

      {!isReauth && (
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <div>
            <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
              账号别名 <span className="text-slate-400">(留空自动使用邮箱)</span>
            </label>
            <input
              type="text"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="例如：主号 Pro+、实验号 B"
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-sm"
            />
          </div>

          <div>
            <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">标签色标</label>
            <AccountColorPicker value={color} onChange={setColor} />
          </div>
        </div>
      )}

      {!isReauth && (
        <div className={`rounded-xl border border-slate-200 dark:border-slate-800 ${compact ? 'p-3' : 'p-3.5'} text-xs`}>
          <ProxyConfigFields
            draft={proxyDraft}
            onDraftChange={setProxyDraft}
            noProxy={noProxy}
            onNoProxyChange={setNoProxy}
            advancedOpen={proxyAdvancedOpen}
            onAdvancedOpenChange={setProxyAdvancedOpen}
            validationError={proxyValidationErr}
            onClearFeedback={() => setProxyValidationErr('')}
            title="独立代理覆盖（可选）"
            noneLabel="继承全局代理"
            noneDescription="未覆盖，该账号将沿用系统全局代理（支持直接粘贴完整代理地址自动识别）。"
          />
        </div>
      )}

      {mode === 'oauth' ? (
        <form onSubmit={handleExchangeOAuth} className="space-y-3.5">
          <div className="rounded-xl border border-sky-500/30 bg-sky-500/5 p-3 text-xs text-slate-600 dark:text-slate-300 space-y-1">
            <div className="font-semibold text-sky-600 dark:text-sky-400">操作步骤（与官方 colab CLI 同一安全授权页）</div>
            <p>1. 点击下方「生成授权链接」，在浏览器打开（<strong>多号登录建议用浏览器无痕/隐私窗口</strong>，以便选择不同的 Google 账号）。</p>
            <p>2. 完成授权后 Google 页面会展示一段授权码，复制并粘贴到下方输入框提交即可。</p>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={handleStartOAuth}
              disabled={startingOAuth}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-sky-500 hover:bg-sky-400 text-slate-950 text-xs font-semibold cursor-pointer disabled:opacity-50"
            >
              {startingOAuth ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <ExternalLink className="w-3.5 h-3.5" />}
              {authUrl ? '重新生成授权链接' : '生成 Google 授权链接'}
            </button>
            {authUrl && (
              <>
                <a
                  href={authUrl}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl border border-amber-500/40 bg-amber-500/10 text-amber-600 dark:text-amber-300 text-xs font-medium hover:bg-amber-500/20"
                >
                  打开授权页 <ExternalLink className="w-3.5 h-3.5" />
                </a>
                <button
                  type="button"
                  onClick={async () => {
                    await navigator.clipboard.writeText(authUrl);
                    pushToast({ type: 'success', title: '授权链接已复制，可在无痕窗口打开' });
                  }}
                  className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl border border-slate-200 dark:border-slate-700 text-xs hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
                >
                  <Copy className="w-3.5 h-3.5" /> 复制链接
                </button>
              </>
            )}
          </div>

          {authUrl && (
            <div>
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
                粘贴 Google 返回的授权码 (Authorization Code)
              </label>
              <input
                type="text"
                value={authCode}
                onChange={(e) => setAuthCode(e.target.value)}
                placeholder="4/0A..."
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3.5 py-2.5 text-sm font-mono focus:outline-none focus:ring-2 focus:ring-amber-500/50"
              />
            </div>
          )}

          {!isReauth && (
            <label className="flex items-center gap-2 text-xs text-slate-600 dark:text-slate-300 cursor-pointer">
              <input
                type="checkbox"
                checked={setDefault}
                onChange={(e) => setSetDefault(e.target.checked)}
                className="accent-amber-500 rounded"
              />
              添加后设为默认账号（新建设备时默认选中）
            </label>
          )}

          <div className="flex items-center justify-end gap-2 pt-2 border-t border-slate-200 dark:border-slate-800">
            {onCancel && (
              <button
                type="button"
                onClick={onCancel}
                className="px-4 py-2 rounded-xl text-xs font-medium border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                {cancelLabel}
              </button>
            )}
            <button
              type="submit"
              disabled={exchanging || !flowId || !authCode.trim()}
              className="inline-flex items-center gap-1.5 px-5 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer disabled:opacity-50"
            >
              {exchanging ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <CheckCircle2 className="w-3.5 h-3.5" />}
              {submitLabelOverride || (isReauth ? '验证并更新凭据' : '验证并添加账号')}
            </button>
          </div>
        </form>
      ) : (
        <form onSubmit={handleCreateADC} className="space-y-3.5">
          <div className="flex flex-wrap items-center gap-3 text-xs">
            <label className="flex items-center gap-1.5 cursor-pointer">
              <input
                type="radio"
                checked={adcInputType === 'json'}
                onChange={() => setAdcInputType('json')}
                className="accent-amber-500"
              />
              上传或粘贴 JSON 内容（自动托管至安全目录）
            </label>
            <label className="flex items-center gap-1.5 cursor-pointer">
              <input
                type="radio"
                checked={adcInputType === 'path'}
                onChange={() => setAdcInputType('path')}
                className="accent-amber-500"
              />
              引用服务器本地 JSON 文件路径
            </label>
          </div>

          {adcInputType === 'json' ? (
            <div className="space-y-2">
              <div className="flex items-center justify-between">
                <span className="text-xs text-slate-500">支持 authorized_user 或 service_account 格式 JSON</span>
                <label className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg border border-slate-200 dark:border-slate-700 text-xs hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer">
                  <Upload className="w-3.5 h-3.5" />
                  选择 .json 文件
                  <input
                    type="file"
                    accept=".json,application/json"
                    className="hidden"
                    onChange={(e) => void handleADCFilePick(e.target.files?.[0])}
                  />
                </label>
              </div>
              <textarea
                rows={compact ? 4 : 6}
                value={credentialsJSON}
                onChange={(e) => setCredentialsJSON(e.target.value)}
                placeholder='{"type":"authorized_user","client_id":"...","client_secret":"...","refresh_token":"..."}'
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 p-3 text-xs font-mono"
              />
            </div>
          ) : (
            <div>
              <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
                服务器凭据 JSON 路径
              </label>
              <input
                type="text"
                value={credentialsPath}
                onChange={(e) => setCredentialsPath(e.target.value)}
                placeholder="~/.config/gcloud/application_default_credentials_work.json"
                className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs font-mono"
              />
            </div>
          )}

          <div>
            <label className="block text-xs font-medium text-slate-600 dark:text-slate-300 mb-1">
              邮箱备注 <span className="text-slate-400">(可选，后台 whoami 后会自动同步)</span>
            </label>
            <input
              type="email"
              value={emailHint}
              onChange={(e) => setEmailHint(e.target.value)}
              placeholder="user@gmail.com"
              className="w-full rounded-xl border border-slate-300 dark:border-slate-700 bg-slate-50 dark:bg-slate-950 px-3 py-2 text-xs"
            />
          </div>

          <label className="flex items-center gap-2 text-xs text-slate-600 dark:text-slate-300 cursor-pointer">
            <input
              type="checkbox"
              checked={setDefault}
              onChange={(e) => setSetDefault(e.target.checked)}
              className="accent-amber-500 rounded"
            />
            添加后设为默认账号
          </label>

          <div className="flex items-center justify-end gap-2 pt-2 border-t border-slate-200 dark:border-slate-800">
            {onCancel && (
              <button
                type="button"
                onClick={onCancel}
                className="px-4 py-2 rounded-xl text-xs font-medium border border-slate-200 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
              >
                {cancelLabel}
              </button>
            )}
            <button
              type="submit"
              disabled={creatingADC}
              className="inline-flex items-center gap-1.5 px-5 py-2 rounded-xl text-xs font-semibold bg-amber-500 hover:bg-amber-400 text-slate-950 cursor-pointer disabled:opacity-50"
            >
              {creatingADC ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <CheckCircle2 className="w-3.5 h-3.5" />}
              {submitLabelOverride || '保存并验证账号'}
            </button>
          </div>
        </form>
      )}
    </div>
  );
};

interface AddAccountModalProps {
  open: boolean;
  reauthAccount?: AccountSummary | null;
  onClose: () => void;
  onSaved: (acc: AccountSummary) => void;
}

export const AddAccountModal: React.FC<AddAccountModalProps> = ({
  open,
  reauthAccount,
  onClose,
  onSaved,
}) => {
  if (!open) return null;
  const isReauth = Boolean(reauthAccount);

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-2 sm:p-4">
      <div className="w-full max-w-2xl rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden">
        <div className="flex items-center justify-between px-5 py-4 border-b border-slate-200 dark:border-slate-800">
          <div className="flex items-center gap-2.5">
            <div className="p-2 rounded-lg bg-amber-500/15 text-amber-500">
              <KeyRound className="w-5 h-5" />
            </div>
            <div>
              <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100">
                {isReauth ? `重新授权账号：${reauthAccount?.name}` : '添加 Google Colab 账号'}
              </h2>
              <p className="text-xs text-slate-500 dark:text-slate-400">
                {isReauth
                  ? '刷新该账号的 OAuth2 Refresh Token（仅更新凭据文件，保留设备与配置）'
                  : '每个新增账号均使用独立的凭据文件与 sessions.json，支持多号并发控制'}
              </p>
            </div>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1.5 rounded-lg text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            <X className="w-5 h-5" />
          </button>
        </div>

        <div className="p-5 max-h-[85vh] overflow-y-auto">
          <AccountAuthForm
            reauthAccount={reauthAccount}
            onCancel={onClose}
            onSaved={(acc) => {
              onSaved(acc);
              onClose();
            }}
          />
        </div>
      </div>
    </div>
  );
};
