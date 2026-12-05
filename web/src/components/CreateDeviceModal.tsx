import React, { useEffect, useState } from 'react';
import { Cloud } from 'lucide-react';
import { api } from '../api/client';
import { CREATE_COLAB_DEVICE_LABEL, getHardwarePreset } from '../constants/hardware';
import type { AccountSummary, Job, UsageInfo } from '../types';
import { isAccountReadyForColab } from './AccountBadge';
import {
  ColabDeviceCreateForm,
  DEFAULT_COLAB_CREATE_VALUES,
  type ColabDeviceCreateValues,
} from './ColabDeviceCreateForm';
import { useToast } from './Toast';
import { Modal } from './ui/Modal';

interface CreateDeviceModalProps {
  open: boolean;
  usage?: UsageInfo | null;
  accounts?: AccountSummary[];
  defaultAccountId?: string;
  initialAccountId?: string;
  onClose: () => void;
  onCreated: (job: Job) => void;
}

export const CreateDeviceModal: React.FC<CreateDeviceModalProps> = ({
  open,
  usage,
  accounts = [],
  defaultAccountId = 'default',
  initialAccountId,
  onClose,
  onCreated,
}) => {
  const { pushToast } = useToast();
  const readyAccounts = accounts.filter(isAccountReadyForColab);
  const enabledAccounts = accounts.filter((a) => a.enabled);
  const selectableAccounts = readyAccounts.length > 0 ? readyAccounts : enabledAccounts;

  const resolvePreferredAccount = () => {
    if (initialAccountId && initialAccountId !== 'all' && selectableAccounts.some((a) => a.id === initialAccountId)) {
      return initialAccountId;
    }
    if (selectableAccounts.some((a) => a.id === defaultAccountId)) {
      return defaultAccountId;
    }
    return selectableAccounts[0]?.id || defaultAccountId || 'default';
  };

  const [values, setValues] = useState<ColabDeviceCreateValues>(() => ({
    accountId: resolvePreferredAccount(),
    ...DEFAULT_COLAB_CREATE_VALUES,
  }));
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (!open) {
      setSubmitting(false);
    } else {
      setValues({
        accountId: resolvePreferredAccount(),
        ...DEFAULT_COLAB_CREATE_VALUES,
      });
    }
  }, [open, initialAccountId, defaultAccountId]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (accounts.length > 0 && selectableAccounts.length === 0) {
      pushToast({ type: 'error', title: '无可用启用账号', detail: '请先在“账号管理”中启用至少一个 Colab 账号' });
      return;
    }
    const preset = getHardwarePreset(values.hardware);
    setSubmitting(true);
    try {
      const { job } = await api.createSession({
        account_id: values.accountId || undefined,
        name: values.name.trim(),
        gpu: preset.gpu,
        tpu: preset.tpu,
        high_mem: preset.singleShape ? false : values.highMem,
        auto_retry: values.autoRetry,
        retry_interval_sec: values.retryInterval,
        max_retries: values.maxRetries,
      });
      pushToast({
        type: 'info',
        title: '已加入后台创建调度队列',
        detail: values.autoRetry
          ? `${job.title} · 遇到 503/资源不足将每 ${values.retryInterval}s 自动重试直到成功`
          : `${job.title} · 正在后台创建中`,
      });
      onCreated(job);
      onClose();
    } catch (err) {
      pushToast({
        type: 'error',
        title: '提交后台创建任务失败',
        detail: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      busy={submitting}
      title={CREATE_COLAB_DEVICE_LABEL}
      subtitle="提交后立即关闭弹窗在后台执行，不阻塞您继续操作其他页面"
      icon={<Cloud className="w-5 h-5 text-amber-500" />}
      maxWidth="3xl"
    >
      <ColabDeviceCreateForm
        values={values}
        onChange={setValues}
        accounts={accounts}
        usage={usage}
        defaultAccountId={defaultAccountId}
        submitting={submitting}
        submitLabel={CREATE_COLAB_DEVICE_LABEL}
        submitIcon={<Cloud className="w-4 h-4" />}
        secondaryActions={
          <button
            type="button"
            onClick={onClose}
            className="px-4 py-2 rounded-xl text-xs font-medium border border-slate-300 dark:border-slate-700 text-slate-700 dark:text-slate-300 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer"
          >
            取消
          </button>
        }
        onSubmit={handleSubmit}
      />
    </Modal>
  );
};
