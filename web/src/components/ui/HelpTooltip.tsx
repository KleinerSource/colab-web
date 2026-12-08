import React, { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { HelpCircle } from 'lucide-react';

export interface HelpTooltipProps {
  title?: string;
  content: React.ReactNode;
  ariaLabel?: string;
  tone?: 'default' | 'warning';
  widthPx?: number;
}

interface TooltipCoords {
  top: number;
  left: number;
  placeBelow: boolean;
}

export const HelpTooltip: React.FC<HelpTooltipProps> = ({
  title,
  content,
  ariaLabel,
  tone = 'default',
  widthPx = 288,
}) => {
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const [open, setOpen] = useState(false);
  const [coords, setCoords] = useState<TooltipCoords | null>(null);

  const updatePosition = useCallback(() => {
    const el = triggerRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const maxW = Math.min(widthPx, Math.max(200, window.innerWidth - 24));
    const placeBelow = rect.top < 180;
    const rawLeft = rect.left + rect.width / 2 - maxW / 2;
    const left = Math.min(Math.max(12, rawLeft), Math.max(12, window.innerWidth - maxW - 12));
    const top = placeBelow ? rect.bottom + 8 : rect.top - 8;
    setCoords({ top, left, placeBelow });
  }, [widthPx]);

  useLayoutEffect(() => {
    if (!open) {
      setCoords(null);
      return;
    }
    updatePosition();
  }, [open, updatePosition]);

  useEffect(() => {
    if (!open) return;
    const close = () => setOpen(false);
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        setOpen(false);
      }
    };
    const onPointerDown = (e: MouseEvent) => {
      if (triggerRef.current && triggerRef.current.contains(e.target as Node)) {
        return;
      }
      setOpen(false);
    };
    window.addEventListener('scroll', close, true);
    window.addEventListener('resize', close);
    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('mousedown', onPointerDown);
    return () => {
      window.removeEventListener('scroll', close, true);
      window.removeEventListener('resize', close);
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('mousedown', onPointerDown);
    };
  }, [open]);

  const iconCls =
    tone === 'warning'
      ? 'text-amber-500 hover:text-amber-400 focus:text-amber-400'
      : 'text-slate-400 hover:text-amber-500 focus:text-amber-500';

  const resolvedWidth =
    typeof window !== 'undefined' ? Math.min(widthPx, Math.max(200, window.innerWidth - 24)) : widthPx;

  return (
    <span className="inline-flex items-center shrink-0">
      <button
        ref={triggerRef}
        type="button"
        aria-label={ariaLabel || title || '查看参数说明'}
        onMouseEnter={() => setOpen(true)}
        onMouseLeave={() => setOpen(false)}
        onFocus={() => setOpen(true)}
        onBlur={() => setOpen(false)}
        onClick={(e) => {
          e.preventDefault();
          e.stopPropagation();
          setOpen((v) => !v);
        }}
        className={`inline-flex items-center justify-center p-0.5 rounded-full focus:outline-none cursor-help transition-colors ${iconCls}`}
      >
        <HelpCircle className="w-3.5 h-3.5" />
      </button>
      {open &&
        coords &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            role="tooltip"
            style={{
              position: 'fixed',
              top: coords.top,
              left: coords.left,
              width: resolvedWidth,
              transform: coords.placeBelow ? 'translateY(0)' : 'translateY(-100%)',
            }}
            className="z-[90] pointer-events-none rounded-xl border border-slate-200 dark:border-slate-700 bg-slate-900/95 text-slate-100 px-3 py-2.5 text-[11px] font-normal leading-relaxed shadow-xl whitespace-normal"
          >
            {title && (
              <div className="font-semibold text-amber-300 mb-1">
                {title}
              </div>
            )}
            <div className="text-slate-200 space-y-1">{content}</div>
          </div>,
          document.body
        )}
    </span>
  );
};
