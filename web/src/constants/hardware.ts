export interface HardwarePreset {
  id: string;
  label: string;
  realModel: string;
  category: 'CPU' | 'GPU' | 'TPU';
  gpu?: string;
  tpu?: string;
  singleShape?: boolean;
  vramOrMem: string;
  rateLabel: string;
  avgCU: number;
  priceHint: string;
  desc: string;
  badge?: string;
  nvencBadge?: string;
  nvencWarning?: string;
}

export const PRICING_DISCLAIMER =
  '费用按 Google Colab 动态计算单元参考费率（1 CU ≈ $0.10）估算，实际消耗会随地区与实时负载动态浮动。';

export const CREATE_COLAB_DEVICE_LABEL = '创建 Colab 设备';
export const CREATE_COLAB_BTN_PRIMARY_CLASS =
  'bg-amber-500 hover:bg-amber-400 text-slate-950 font-semibold transition-colors cursor-pointer';
export const CREATE_COLAB_BTN_TINTED_CLASS =
  'border border-amber-500/40 bg-amber-500/10 text-amber-600 dark:text-amber-400 hover:bg-amber-500/20 font-semibold transition-colors cursor-pointer';

export const COLAB_DISPATCH_LIMIT_DEVICE_TYPES = [
  { id: 'G4', label: 'G4', hint: 'RTX PRO 6000' },
  { id: 'L4', label: 'L4', hint: '24GB' },
  { id: 'T4', label: 'T4', hint: '16GB' },
  { id: 'A100', label: 'A100', hint: '40/80GB' },
  { id: 'H100', label: 'H100', hint: '80GB' },
  { id: 'V100', label: 'V100', hint: '16GB' },
] as const;

export const HARDWARE_PRESETS: HardwarePreset[] = [
  {
    id: 'CPU',
    label: 'CPU',
    realModel: '标准 / 高内存虚拟 CPU (Xeon / EPYC)',
    category: 'CPU',
    vramOrMem: 'Standard: ~2 vCPU · 12.7 GB RAM / High-RAM: ~8 vCPU · 51 GB RAM',
    rateLabel: '~0.07–0.11 CU/hr',
    avgCU: 0.08,
    priceHint: '≈ $0.01/hr',
    desc: '轻量脚本、数据预处理与文档解析，最省计算单元',
    badge: '最省算力',
  },
  {
    id: 'T4',
    label: 'T4',
    realModel: 'NVIDIA Tesla T4 (Turing)',
    category: 'GPU',
    gpu: 'T4',
    vramOrMem: '16 GB GDDR6 VRAM · 12.7 / 51 GB RAM',
    rateLabel: '~1.07–1.27 CU/hr',
    avgCU: 1.17,
    priceHint: '≈ $0.11–$0.13/hr',
    desc: '入门 GPU，适合中小模型推理、LoRA 微调与常规 CUDA 实验',
    badge: '性价比',
  },
  {
    id: 'L4',
    label: 'L4',
    realModel: 'NVIDIA L4 (Ada Lovelace)',
    category: 'GPU',
    gpu: 'L4',
    singleShape: true,
    vramOrMem: '24 GB GDDR6 VRAM · ~53 GB RAM (单规格)',
    rateLabel: '~1.54–1.94 CU/hr',
    avgCU: 1.74,
    priceHint: '≈ $0.15–$0.19/hr',
    desc: '24GB 显存且支持 BF16/FP8，多模态与 7B-14B 模型推理优选',
    badge: '推理优选',
  },
  {
    id: 'A100',
    label: 'A100',
    realModel: 'NVIDIA A100 SXM4 (Ampere)',
    category: 'GPU',
    gpu: 'A100',
    vramOrMem: '40 / 80 GB HBM2e VRAM · 83.5 / 167 GB RAM',
    rateLabel: '~5.30–6.77 CU/hr',
    avgCU: 6.0,
    priceHint: '≈ $0.53–$0.68/hr',
    desc: '高带宽 HBM2e 显存，大批量训练与全量微调主力卡（需 Pro/Pro+）',
    badge: '训练主力',
    nvencBadge: '无 NVENC',
    nvencWarning: '该 GPU 无硬件 NVENC 编码器，无法用于 Jasna HEVC 硬件编码（推荐选择 L4 / T4 / G4）',
  },
  {
    id: 'G4',
    label: 'G4',
    realModel: 'NVIDIA RTX PRO 6000 Blackwell',
    category: 'GPU',
    gpu: 'G4',
    vramOrMem: '96 GB GDDR7 VRAM · ~176 GB RAM · 48 vCPU',
    rateLabel: '~8.90–10.05 CU/hr',
    avgCU: 9.5,
    priceHint: '≈ $0.89–$1.01/hr',
    desc: '96GB 超大显存 Blackwell 工作站架构卡，适合超大上下文与大模型部署',
    badge: '96GB Blackwell',
  },
  {
    id: 'H100',
    label: 'H100',
    realModel: 'NVIDIA H100 (Hopper)',
    category: 'GPU',
    gpu: 'H100',
    vramOrMem: '80 GB HBM3 VRAM · ~167 GB RAM',
    rateLabel: '~18.05 CU/hr',
    avgCU: 18.05,
    priceHint: '≈ $1.81/hr',
    desc: '旗舰 Hopper 架构 + FP8 Transformer Engine，极速训练首选',
    badge: '旗舰算力',
    nvencBadge: '无 NVENC',
    nvencWarning: '该 GPU 无硬件 NVENC 编码器，无法用于 Jasna HEVC 硬件编码（推荐选择 L4 / T4 / G4）',
  },
  {
    id: 'V5E1',
    label: 'TPU v5e-1',
    realModel: 'Google TPU v5e-1 (v5 Lite)',
    category: 'TPU',
    tpu: 'V5E1',
    singleShape: true,
    vramOrMem: '16 GB HBM · ~47 GB RAM (单规格)',
    rateLabel: '~2.92 CU/hr',
    avgCU: 2.92,
    priceHint: '≈ $0.29/hr',
    desc: '适合 JAX / Flax / PyTorch XLA 矩阵计算与中小型 TPU 实验',
    badge: 'TPU',
  },
  {
    id: 'V6E1',
    label: 'TPU v6e-1',
    realModel: 'Google TPU v6e-1 (Trillium)',
    category: 'TPU',
    tpu: 'V6E1',
    singleShape: true,
    vramOrMem: '32 GB HBM · ~170 GB RAM (单规格)',
    rateLabel: '~4.08 CU/hr',
    avgCU: 4.08,
    priceHint: '≈ $0.41/hr',
    desc: '新一代 Trillium TPU，32GB HBM 与更高张量吞吐',
    badge: '新一代 TPU',
  },
];

export function getHardwarePreset(id: string): HardwarePreset {
  return HARDWARE_PRESETS.find((p) => p.id === id) || HARDWARE_PRESETS[0];
}

export interface AccountHardwareEligibility {
  subscriptionTier?: string;
  subscriptionTierSource?: string;
  eligibleGpus?: string[];
  ineligibleGpus?: string[];
  eligibleTpus?: string[];
  ineligibleTpus?: string[];
}

function normalizeUpperList(list?: string[]): string[] {
  return (list || []).map((x) => x.trim().toUpperCase()).filter(Boolean);
}

function formatTierLabelForLimit(tier?: string, source?: string): string {
  const isInferred = (source || '').trim().toLowerCase() === 'ccu_info';
  switch ((tier || '').trim().toLowerCase()) {
    case 'pro_plus':
      return isInferred ? 'Pro+ / Ultra' : 'Colab Pro+';
    case 'pro':
      return isInferred ? 'Pro / 付费' : 'Colab Pro';
    case 'paid':
      return '付费算力';
    case 'free':
      return '免费版';
    default:
      return '当前账号';
  }
}

export function getHardwareRestrictionReason(
  preset: HardwarePreset,
  elig?: AccountHardwareEligibility,
): string | null {
  const normTier = (elig?.subscriptionTier || '').trim().toLowerCase();
  const eligGpus = normalizeUpperList(elig?.eligibleGpus);
  const ineligGpus = normalizeUpperList(elig?.ineligibleGpus);
  const eligTpus = normalizeUpperList(elig?.eligibleTpus);
  const ineligTpus = normalizeUpperList(elig?.ineligibleTpus);

  if (
    !normTier &&
    eligGpus.length === 0 &&
    ineligGpus.length === 0 &&
    eligTpus.length === 0 &&
    ineligTpus.length === 0
  ) {
    return null;
  }

  if (preset.category === 'CPU') {
    return null;
  }

  const tierLabel = formatTierLabelForLimit(normTier, elig?.subscriptionTierSource);

  if (preset.category === 'GPU') {
    const gpu = (preset.gpu || preset.id).toUpperCase();
    if (ineligGpus.includes(gpu)) {
      return eligGpus.length > 0
        ? `${tierLabel}不支持 ${gpu}（可用 GPU：${eligGpus.join(' / ')}）`
        : `${tierLabel}不支持 ${gpu}`;
    }
    if (eligGpus.length > 0 && !eligGpus.includes(gpu)) {
      return `${tierLabel}不支持 ${gpu}（可用 GPU：${eligGpus.join(' / ')}）`;
    }
    if (eligGpus.length === 0 && normTier === 'free' && gpu !== 'T4') {
      return `免费版账号不支持 ${gpu}，仅支持 CPU 或 T4`;
    }
    return null;
  }

  if (preset.category === 'TPU') {
    const tpu = (preset.tpu || preset.id).toUpperCase();
    if (ineligTpus.includes(tpu)) {
      return eligTpus.length > 0
        ? `${tierLabel}不支持 TPU ${tpu}（可用 TPU：${eligTpus.join(' / ')}）`
        : `${tierLabel}不支持 TPU ${tpu}`;
    }
    if (eligTpus.length > 0 && !eligTpus.includes(tpu)) {
      return `${tierLabel}不支持 TPU ${tpu}（可用 TPU：${eligTpus.join(' / ')}）`;
    }
    if (eligTpus.length === 0 && normTier === 'free' && (tpu === 'V6E1' || eligGpus.length > 0)) {
      return `${tierLabel}不支持 TPU ${tpu}`;
    }
    return null;
  }

  return null;
}

export function getHighMemRestrictionReason(
  preset: HardwarePreset,
  elig?: AccountHardwareEligibility,
): string | null {
  if (preset.singleShape) {
    return null;
  }
  const normTier = (elig?.subscriptionTier || '').trim().toLowerCase();
  if (normTier === 'free') {
    return '免费版账号不支持高内存规格 (High-RAM)，仅付费或 Colab Pro / Pro+ 账号可用';
  }
  return null;
}

export function pickAllowedHardwareId(
  currentId: string,
  elig?: AccountHardwareEligibility,
): string {
  const current = getHardwarePreset(currentId);
  if (!getHardwareRestrictionReason(current, elig)) {
    return current.id;
  }
  const t4 = getHardwarePreset('T4');
  if (!getHardwareRestrictionReason(t4, elig)) {
    return t4.id;
  }
  const firstAllowedGPU = HARDWARE_PRESETS.find(
    (p) => p.category === 'GPU' && !getHardwareRestrictionReason(p, elig),
  );
  if (firstAllowedGPU) {
    return firstAllowedGPU.id;
  }
  return 'CPU';
}
