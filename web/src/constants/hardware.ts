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
}

export const PRICING_DISCLAIMER =
  '费用按 Google Colab 动态计算单元参考费率（1 CU ≈ $0.10）估算，实际消耗会随地区与实时负载动态浮动。';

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
