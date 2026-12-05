import React, { useEffect, useRef, useState } from 'react';
import { AlertTriangle, Check, ChevronDown, Coins, Cpu, Flame, Info, Lock, Sparkles } from 'lucide-react';
import {
  getHardwarePreset,
  getHardwareRestrictionReason,
  HARDWARE_PRESETS,
  PRICING_DISCLAIMER,
  type AccountHardwareEligibility,
  type HardwarePreset,
} from '../constants/hardware';
import { getSubscriptionTierMeta } from './AccountBadge';

interface HardwareSelectorProps {
  selected: string;
  onSelect: (id: string) => void;
  balance?: number;
  subscriptionTier?: string;
  subscriptionTierSource?: string;
  eligibleGpus?: string[];
  ineligibleGpus?: string[];
  eligibleTpus?: string[];
  ineligibleTpus?: string[];
  disabled?: boolean;
  compact?: boolean;
}

export const HardwareSelector: React.FC<HardwareSelectorProps> = ({
  selected,
  onSelect,
  balance,
  subscriptionTier,
  subscriptionTierSource,
  eligibleGpus,
  ineligibleGpus,
  eligibleTpus,
  ineligibleTpus,
  disabled,
  compact = false,
}) => {
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState<'ALL' | 'CPU' | 'GPU' | 'TPU'>('ALL');
  const containerRef = useRef<HTMLDivElement>(null);

  const current: HardwarePreset = getHardwarePreset(selected);
  const visiblePresets =
    filter === 'ALL' ? HARDWARE_PRESETS : HARDWARE_PRESETS.filter((p) => p.category === filter);

  const estHours =
    balance !== undefined && current.avgCU > 0 ? Math.max(0, balance / current.avgCU) : null;
  const tierMeta = getSubscriptionTierMeta(subscriptionTier, subscriptionTierSource);
  const elig: AccountHardwareEligibility = {
    subscriptionTier,
    subscriptionTierSource,
    eligibleGpus,
    ineligibleGpus,
    eligibleTpus,
    ineligibleTpus,
  };
  const currentRestriction = getHardwareRestrictionReason(current, elig);

  const getPresetAvailability = (p: HardwarePreset): 'eligible' | 'ineligible' | 'unknown' => {
    if (p.category === 'CPU') return 'unknown';
    const key = (p.gpu || p.tpu || p.id).toUpperCase();
    const eligList = (p.category === 'TPU' ? eligibleTpus : eligibleGpus)?.map((x) => x.toUpperCase()) || [];
    const ineligList = (p.category === 'TPU' ? ineligibleTpus : ineligibleGpus)?.map((x) => x.toUpperCase()) || [];
    if (eligList.includes(key)) return 'eligible';
    if (ineligList.includes(key)) return 'ineligible';
    return 'unknown';
  };

  useEffect(() => {
    if (!open) return;
    const handlePointerDown = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [open]);

  const renderCategoryIcon = (category: HardwarePreset['category']) => {
    if (category === 'GPU') return <Flame className="w-4 h-4" />;
    if (category === 'TPU') return <Sparkles className="w-4 h-4" />;
    return <Cpu className="w-4 h-4" />;
  };

  const categoryIconBoxClass = (category: HardwarePreset['category']) =>
    category === 'GPU'
      ? 'bg-emerald-500/15 text-emerald-500'
      : category === 'TPU'
      ? 'bg-violet-500/15 text-violet-500'
      : 'bg-sky-500/15 text-sky-500';

  return (
    <div ref={containerRef} className="space-y-2.5">
      <div className="relative">
        {/* Dropdown Trigger (displays current selected card summary) */}
        <button
          type="button"
          disabled={disabled}
          onClick={() => setOpen((v) => !v)}
          aria-expanded={open}
          className={`w-full text-left p-3 rounded-xl border transition-all flex items-center justify-between gap-3 cursor-pointer disabled:opacity-60 ${
            open
              ? 'border-amber-500 bg-amber-500/10 ring-2 ring-amber-500/30'
              : 'border-slate-300 dark:border-slate-700 bg-slate-50/90 dark:bg-slate-950/80 hover:border-amber-500/60'
          }`}
        >
          <div className="flex items-center gap-3 min-w-0 flex-1">
            <div className={`p-2 rounded-lg shrink-0 ${categoryIconBoxClass(current.category)}`}>
              {renderCategoryIcon(current.category)}
            </div>
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-xs font-mono font-bold px-1.5 py-0.5 rounded bg-slate-200 dark:bg-slate-800 text-slate-900 dark:text-slate-100">
                  {current.label}
                </span>
                <span className="text-xs font-semibold text-slate-900 dark:text-slate-100 truncate">
                  {current.realModel}
                </span>
                {current.badge && (
                  <span className="text-[10px] px-1.5 py-0.5 rounded-full bg-amber-500/20 text-amber-600 dark:text-amber-300 font-medium">
                    {current.badge}
                  </span>
                )}
                {current.nvencBadge && (
                  <span
                    title={current.nvencWarning}
                    className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded-full bg-rose-500/15 text-rose-600 dark:text-rose-400 border border-rose-500/30 font-medium"
                  >
                    <AlertTriangle className="w-2.5 h-2.5" /> {current.nvencBadge}
                  </span>
                )}
                {currentRestriction && (
                  <span className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded-full bg-rose-500/15 text-rose-500 dark:text-rose-400 font-medium">
                    <Lock className="w-2.5 h-2.5" /> 等级受限
                  </span>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5 mt-1 text-[11px] text-slate-500 dark:text-slate-400">
                <span className="font-mono">{current.vramOrMem}</span>
                <span className="inline-flex items-center gap-1 font-mono font-semibold text-amber-500">
                  <Coins className="w-3 h-3" /> {current.rateLabel} ({current.priceHint})
                </span>
              </div>
            </div>
          </div>

          <ChevronDown
            className={`w-4 h-4 text-slate-400 shrink-0 transition-transform duration-150 ${
              open ? 'rotate-180 text-amber-500' : ''
            }`}
          />
        </button>

        {/* Dropdown Popover with full hardware cards */}
        {open && (
          <div className="absolute left-0 right-0 top-full mt-2 z-50 rounded-2xl border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-900 shadow-2xl p-3 space-y-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2 pb-1 border-b border-slate-200 dark:border-slate-800">
              <div className="flex items-center gap-1.5">
                {(['ALL', 'GPU', 'TPU', 'CPU'] as const).map((cat) => (
                  <button
                    key={cat}
                    type="button"
                    onClick={() => setFilter(cat)}
                    className={`px-2.5 py-1 rounded-lg text-[11px] font-medium border transition-colors cursor-pointer ${
                      filter === cat
                        ? 'border-amber-500 bg-amber-500/15 text-amber-400'
                        : 'border-slate-200 dark:border-slate-800 text-slate-500 hover:text-slate-300'
                    }`}
                  >
                    {cat === 'ALL' ? '全部规格' : cat}
                  </button>
                ))}
              </div>
              <span className="text-[11px] text-slate-400">
                {tierMeta ? `当前等级：${tierMeta.label}` : '可用性取决于当前账号 Colab 订阅等级'}
              </span>
            </div>

            <div
              className={`grid gap-2.5 max-h-[340px] overflow-y-auto pr-1 ${
                compact ? 'grid-cols-1' : 'grid-cols-1 sm:grid-cols-2'
              }`}
            >
              {visiblePresets.map((p) => {
                const active = selected === p.id;
                const avail = getPresetAvailability(p);
                const restrictionReason = getHardwareRestrictionReason(p, elig);
                const isRestricted = Boolean(restrictionReason);
                return (
                  <button
                    key={p.id}
                    type="button"
                    disabled={disabled || isRestricted}
                    onClick={() => {
                      if (isRestricted) return;
                      onSelect(p.id);
                      setOpen(false);
                    }}
                    title={restrictionReason || undefined}
                    className={`text-left p-3 rounded-xl border transition-all flex items-start gap-3 ${
                      isRestricted
                        ? 'opacity-55 cursor-not-allowed border-slate-200/70 dark:border-slate-800/70 bg-slate-100/60 dark:bg-slate-950/40'
                        : active
                        ? 'cursor-pointer border-amber-500 bg-amber-500/10 ring-1 ring-amber-500/40'
                        : 'cursor-pointer border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 hover:border-slate-300 dark:hover:border-slate-700'
                    }`}
                  >
                    <div className={`p-2 rounded-lg shrink-0 mt-0.5 ${categoryIconBoxClass(p.category)}`}>
                      {renderCategoryIcon(p.category)}
                    </div>

                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex flex-wrap items-center justify-between gap-1.5">
                        <div className="flex flex-wrap items-center gap-1.5 min-w-0">
                          <span className="text-xs font-mono font-bold px-1.5 py-0.5 rounded bg-slate-200 dark:bg-slate-800 text-slate-800 dark:text-slate-100">
                            {p.label}
                          </span>
                          {p.badge && (
                            <span className="text-[10px] px-1.5 py-0.5 rounded-full bg-amber-500/20 text-amber-600 dark:text-amber-300 font-medium">
                              {p.badge}
                            </span>
                          )}
                          {p.nvencBadge && (
                            <span
                              title={p.nvencWarning}
                              className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded-full bg-rose-500/15 text-rose-600 dark:text-rose-400 border border-rose-500/30 font-medium"
                            >
                              <AlertTriangle className="w-2.5 h-2.5" /> {p.nvencBadge}
                            </span>
                          )}
                          {isRestricted ? (
                            <span className="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded-full bg-rose-500/15 text-rose-500 dark:text-rose-400 font-medium">
                              <Lock className="w-2.5 h-2.5" /> 等级受限
                            </span>
                          ) : avail === 'eligible' ? (
                            <span className="text-[10px] px-1.5 py-0.5 rounded-full bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 font-medium">
                              账号可用
                            </span>
                          ) : null}
                        </div>
                        <div className="flex items-center gap-1.5 shrink-0">
                          <span className="inline-flex items-center gap-1 text-[11px] font-mono font-semibold text-amber-500">
                            <Coins className="w-3 h-3" />
                            {p.rateLabel}
                          </span>
                          {active && !isRestricted && <Check className="w-3.5 h-3.5 text-amber-500" />}
                        </div>
                      </div>

                      <div className="text-xs font-semibold text-slate-900 dark:text-slate-100 truncate">
                        {p.realModel}
                      </div>

                      <div className="flex flex-wrap items-center justify-between gap-1 text-[11px] text-slate-500 dark:text-slate-400">
                        <span className="font-mono">{p.vramOrMem}</span>
                        <span className="font-mono text-slate-400">{p.priceHint}</span>
                      </div>

                      <p className="text-[11px] text-slate-500 dark:text-slate-400 leading-snug">{p.desc}</p>
                      {p.nvencWarning && (
                        <p className="text-[11px] text-rose-600 dark:text-rose-400 leading-snug font-medium flex items-start gap-1">
                          <AlertTriangle className="w-3 h-3 shrink-0 mt-0.5" />
                          <span>{p.nvencWarning}</span>
                        </p>
                      )}
                      {restrictionReason && (
                        <p className="text-[11px] text-rose-500 dark:text-rose-400 leading-snug font-medium">
                          {restrictionReason}
                        </p>
                      )}
                    </div>
                  </button>
                );
              })}
            </div>
          </div>
        )}
      </div>

      {current.nvencWarning && (
        <div className="rounded-xl border border-rose-500/35 bg-rose-500/10 px-3.5 py-2 text-[11px] text-rose-700 dark:text-rose-300 flex items-start gap-2">
          <AlertTriangle className="w-3.5 h-3.5 shrink-0 mt-0.5 text-rose-500 dark:text-rose-400" />
          <span>{current.nvencWarning}</span>
        </div>
      )}

      {/* Selected Hardware Cost & Estimate Footer */}
      <div className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50 dark:bg-slate-950/60 px-3.5 py-2 text-[11px] space-y-1">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-slate-600 dark:text-slate-300">
            参考消耗 <strong className="font-mono text-amber-400">{current.rateLabel}</strong> ({current.priceHint})
          </span>
          {estHours !== null && (
            <span className="font-mono text-emerald-400">
              当前余额 {balance?.toFixed(2)} CU ≈ 可运行 {estHours >= 100 ? estHours.toFixed(0) : estHours.toFixed(1)} 小时
            </span>
          )}
        </div>
        <div className="flex items-center gap-1.5 text-slate-400">
          <Info className="w-3.5 h-3.5 shrink-0" />
          <span>{PRICING_DISCLAIMER}</span>
        </div>
      </div>
    </div>
  );
};
