import React, { useEffect } from 'react';
import { createPortal } from 'react-dom';
import { X } from 'lucide-react';
import { useScrollLock } from '../../utils/useScrollLock';

export const OVERLAY_BACKDROP_CLASS = 'bg-black/65';

export type ModalMaxWidth = 'md' | 'lg' | 'xl' | '2xl' | '3xl' | '4xl' | '5xl' | '6xl' | '7xl';

const MAX_WIDTH_CLASSES: Record<ModalMaxWidth, string> = {
  md: 'max-w-md',
  lg: 'max-w-lg',
  xl: 'max-w-xl',
  '2xl': 'max-w-2xl',
  '3xl': 'max-w-3xl',
  '4xl': 'max-w-4xl',
  '5xl': 'max-w-5xl',
  '6xl': 'max-w-6xl',
  '7xl': 'max-w-7xl',
};

export interface ModalProps {
  open: boolean;
  onClose: () => void;
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  icon?: React.ReactNode;
  headerExtra?: React.ReactNode;
  footer?: React.ReactNode;
  maxWidth?: ModalMaxWidth;
  expandedMaxWidth?: ModalMaxWidth;
  sidePanel?: React.ReactNode;
  sidePanelOpen?: boolean;
  sidePanelTitle?: React.ReactNode;
  sidePanelSubtitle?: React.ReactNode;
  sidePanelExtra?: React.ReactNode;
  sidePanelClassName?: string;
  zIndexClass?: string;
  busy?: boolean;
  closeOnBackdrop?: boolean;
  closeOnEsc?: boolean;
  bodyClassName?: string;
  bodyRef?: React.Ref<HTMLDivElement>;
  onBodyScroll?: React.UIEventHandler<HTMLDivElement>;
  panelClassName?: string;
  children: React.ReactNode;
}

export const Modal: React.FC<ModalProps> = ({
  open,
  onClose,
  title,
  subtitle,
  icon,
  headerExtra,
  footer,
  maxWidth = '3xl',
  expandedMaxWidth = '7xl',
  sidePanel,
  sidePanelOpen = false,
  sidePanelTitle,
  sidePanelSubtitle,
  sidePanelExtra,
  sidePanelClassName = 'lg:w-[560px]',
  zIndexClass = 'z-50',
  busy = false,
  closeOnBackdrop = true,
  closeOnEsc = true,
  bodyClassName = 'p-5 space-y-4',
  bodyRef,
  onBodyScroll,
  panelClassName = '',
  children,
}) => {
  useScrollLock(open);

  useEffect(() => {
    if (!open || !closeOnEsc) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !busy) {
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, closeOnEsc, busy, onClose]);

  if (!open) return null;

  const isSideOpen = Boolean(sidePanel && sidePanelOpen);
  const activeMaxWidth = isSideOpen ? expandedMaxWidth : maxWidth;

  const modalContent = (
    <div
      className={`fixed inset-0 ${zIndexClass} flex items-center justify-center ${OVERLAY_BACKDROP_CLASS} p-3 sm:p-4 overscroll-none`}
      role="dialog"
      aria-modal="true"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget && closeOnBackdrop && !busy) {
          onClose();
        }
      }}
    >
      <div
        className={`w-full ${MAX_WIDTH_CLASSES[activeMaxWidth]} max-h-[92dvh] flex flex-col rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 shadow-2xl overflow-hidden text-slate-900 dark:text-slate-100 transition-[max-width] duration-200 ease-out ${panelClassName}`}
      >
        <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-2 px-5 py-4 border-b border-slate-200 dark:border-slate-800 shrink-0">
          <div className="flex items-center gap-2.5 min-w-0">
            {icon && <div className="p-2 rounded-xl bg-slate-100 dark:bg-slate-800/80 shrink-0">{icon}</div>}
            <div className="min-w-0">
              <h2 className="text-base font-semibold text-slate-900 dark:text-slate-100 truncate">{title}</h2>
              {subtitle && <div className="text-xs text-slate-500 dark:text-slate-400 mt-0.5">{subtitle}</div>}
            </div>
          </div>
          <div className="flex flex-wrap items-center justify-end gap-2 ml-auto shrink-0 max-w-full">
            {headerExtra}
            <button
              type="button"
              onClick={onClose}
              disabled={busy}
              aria-label="关闭"
              className="p-1.5 rounded-lg text-slate-400 hover:text-slate-800 dark:hover:text-slate-200 hover:bg-slate-100 dark:hover:bg-slate-800 cursor-pointer disabled:opacity-40"
            >
              <X className="w-5 h-5" />
            </button>
          </div>
        </div>

        {isSideOpen ? (
          <div className="flex-1 min-h-0 flex flex-col lg:flex-row overflow-hidden">
            <div
              ref={bodyRef}
              onScroll={onBodyScroll}
              className={`flex-1 min-w-0 min-h-0 overflow-y-auto overscroll-contain ${bodyClassName}`}
            >
              {children}
            </div>
            <aside
              className={`lg:shrink-0 border-t lg:border-t-0 lg:border-l border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/45 flex flex-col min-h-0 max-h-[45dvh] lg:max-h-none ${sidePanelClassName}`}
            >
              {(sidePanelTitle || sidePanelSubtitle || sidePanelExtra) && (
                <div className="px-4 py-3 border-b border-slate-200 dark:border-slate-800 flex items-start justify-between gap-2 shrink-0 bg-white/60 dark:bg-slate-900/50">
                  <div className="min-w-0">
                    {sidePanelTitle && (
                      <div className="text-xs font-semibold text-slate-800 dark:text-slate-100 truncate">
                        {sidePanelTitle}
                      </div>
                    )}
                    {sidePanelSubtitle && (
                      <div className="text-[11px] text-slate-500 dark:text-slate-400 mt-0.5 truncate">
                        {sidePanelSubtitle}
                      </div>
                    )}
                  </div>
                  {sidePanelExtra && <div className="shrink-0">{sidePanelExtra}</div>}
                </div>
              )}
              <div className="flex-1 min-h-0 overflow-y-auto overscroll-contain p-4 space-y-3.5">{sidePanel}</div>
            </aside>
          </div>
        ) : (
          <div
            ref={bodyRef}
            onScroll={onBodyScroll}
            className={`flex-1 min-h-0 overflow-y-auto overscroll-contain ${bodyClassName}`}
          >
            {children}
          </div>
        )}

        {footer && (
          <div className="px-5 py-3.5 border-t border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/40 shrink-0">
            {footer}
          </div>
        )}
      </div>
    </div>
  );

  return typeof document !== 'undefined' ? createPortal(modalContent, document.body) : modalContent;
};
