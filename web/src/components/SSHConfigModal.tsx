import React, { useEffect, useState } from 'react';
import { Check, Copy, ExternalLink, KeyRound, Terminal, Unplug } from 'lucide-react';
import { api } from '../api/client';
import type { SSHConfigBundle } from '../types';
import { useToast } from './Toast';
import { Modal } from './ui/Modal';

interface SSHConfigModalProps {
  session: string | null;
  onClose: () => void;
}

export const SSHConfigModal: React.FC<SSHConfigModalProps> = ({ session, onClose }) => {
  const { pushToast } = useToast();
  const [bundle, setBundle] = useState<SSHConfigBundle | null>(null);
  const [copiedKey, setCopiedKey] = useState<string>('');
  const [releasing, setReleasing] = useState(false);

  const handleReleasePool = async () => {
    if (!session) return;
    setReleasing(true);
    try {
      const res = await api.disconnectSSHPool(session);
      pushToast({
        type: 'success',
        title: res.disconnected ? `已释放 ${session} 共享 SSH 管道` : `${session} 当前无活跃 SSH 管道`,
        detail: '现在可以切到本地终端或 VS Code 连接，远端 tmux 任务不受影响',
      });
    } catch (err) {
      pushToast({
        type: 'error',
        title: '释放失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setReleasing(false);
    }
  };

  useEffect(() => {
    if (!session) {
      setBundle(null);
      return;
    }
    api.sshConfig(session).then(setBundle).catch((err) => {
      pushToast({ type: 'error', title: '获取 SSH 配置失败', detail: err.message });
    });
  }, [session, pushToast]);

  const isColabTarget = Boolean(session && !session.startsWith('ssh::') && !session.startsWith('local::'));

  const copyText = async (label: string, text: string) => {
    await navigator.clipboard.writeText(text);
    setCopiedKey(label);
    pushToast({ type: 'success', title: `已复制 ${label}` });
    setTimeout(() => setCopiedKey(''), 2000);
  };

  return (
    <Modal
      open={Boolean(session)}
      onClose={onClose}
      title={`SSH 与 IDE 远程连接配置 (${session || ''})`}
      subtitle="支持 OpenSSH ProxyCommand、VS Code Remote-SSH 与 Cursor"
      icon={<Terminal className="w-5 h-5 text-emerald-500" />}
      maxWidth="2xl"
    >
      {!bundle ? (
        <div className="text-sm text-slate-500 dark:text-slate-400 py-8 text-center">正在生成配置...</div>
      ) : (
        <div className="space-y-4">
          {!bundle.key_ready && (
            <div className="rounded-xl border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-800 dark:text-amber-200 flex items-center gap-2">
              <KeyRound className="w-4 h-4 shrink-0 text-amber-500 dark:text-amber-400" />
              <span>尚未检测到 Ed25519/ECDSA SSH 密钥，建议前往“系统设置”或“Web 终端”一键生成。</span>
            </div>
          )}

          {isColabTarget && (
            <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-800 dark:text-amber-200 space-y-2.5">
              <div>
                Colab 限制单设备并发 1 条 SSH 管道：从本机 VS Code / 终端直连前，可先点下方按钮释放网页端共享管道（远端 tmux 后台任务不会停止）。
              </div>
              <div className="flex justify-end">
                <button
                  type="button"
                  onClick={handleReleasePool}
                  disabled={releasing}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-amber-500 text-slate-950 font-semibold hover:bg-amber-400 shrink-0 cursor-pointer"
                >
                  <Unplug className="w-3.5 h-3.5" />
                  {releasing ? '释放中...' : '释放共享 SSH 管道'}
                </button>
              </div>
            </div>
          )}

          <div>
            <div className="flex items-center justify-between mb-1.5">
              <span className="text-xs font-semibold uppercase tracking-wider text-slate-500">~/.ssh/config 片段</span>
              <button
                type="button"
                onClick={() => copyText('~/.ssh/config', bundle.ssh_config_text)}
                className="inline-flex items-center gap-1.5 text-xs px-2.5 py-1 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 cursor-pointer"
              >
                {copiedKey === '~/.ssh/config' ? <Check className="w-3.5 h-3.5 text-emerald-500" /> : <Copy className="w-3.5 h-3.5" />}
                复制配置
              </button>
            </div>
            <pre className="rounded-xl bg-slate-950 border border-slate-800 p-3.5 text-xs font-mono text-emerald-300 overflow-x-auto">
              {bundle.ssh_config_text}
            </pre>
          </div>

          <div>
            <div className="flex items-center justify-between mb-1.5">
              <span className="text-xs font-semibold uppercase tracking-wider text-slate-500">本机命令行直连</span>
              <button
                type="button"
                onClick={() => copyText('CLI 命令', bundle.cli_interactive)}
                className="inline-flex items-center gap-1.5 text-xs px-2.5 py-1 rounded-lg bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 cursor-pointer"
              >
                {copiedKey === 'CLI 命令' ? <Check className="w-3.5 h-3.5 text-emerald-500" /> : <Copy className="w-3.5 h-3.5" />}
                复制
              </button>
            </div>
            <pre className="rounded-xl bg-slate-950 border border-slate-800 p-3 text-xs font-mono text-sky-300 overflow-x-auto">
              {bundle.cli_interactive}
            </pre>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3 pt-2 border-t border-slate-200 dark:border-slate-800">
            <div className="text-xs text-slate-600 dark:text-slate-400">
              先将上方配置追加到本机 <code className="font-mono text-slate-800 dark:text-slate-300">~/.ssh/config</code> 后，即可用 VS Code 直接打开：
            </div>
            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={() => copyText('VS Code 命令', bundle.vscode_command)}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium bg-slate-100 dark:bg-slate-800 hover:bg-slate-200 dark:hover:bg-slate-700 cursor-pointer"
              >
                <Copy className="w-3.5 h-3.5" />
                复制 code 命令
              </button>
              <a
                href={bundle.vscode_uri}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-semibold bg-sky-600 hover:bg-sky-500 text-white"
              >
                <ExternalLink className="w-3.5 h-3.5" />
                在 VS Code 中打开
              </a>
            </div>
          </div>
        </div>
      )}
    </Modal>
  );
};
