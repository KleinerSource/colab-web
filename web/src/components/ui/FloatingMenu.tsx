import React, { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';

export interface FloatingMenuProps {
  open: boolean;
  anchorEl: HTMLElement | null;
  onClose: () => void;
  widthClass?: string;
  zIndexClass?: string;
  children: React.ReactNode;
}

export const FloatingMenu: React.FC<FloatingMenuProps> = ({
  open,
  anchorEl,
  onClose,
  widthClass = 'w-44',
  zIndexClass = 'z-[90]',
  children,
}) => {
  const menuRef = useRef<HTMLDivElement>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  const [coords, setCoords] = useState<{ top: number; left: number; positioned: boolean }>({
    top: 0,
    left: 0,
    positioned: false,
  });

  useLayoutEffect(() => {
    if (!open || !anchorEl) {
      setCoords({ top: 0, left: 0, positioned: false });
      return;
    }

    const updatePosition = () => {
      const menuEl = menuRef.current;
      if (!menuEl || !anchorEl.isConnected) return;

      const anchorRect = anchorEl.getBoundingClientRect();
      const menuRect = menuEl.getBoundingClientRect();
      const vw = window.innerWidth;
      const vh = window.innerHeight;
      const margin = 8;
      const gap = 4;

      const maxLeft = Math.max(margin, vw - menuRect.width - margin);
      const rawLeft = anchorRect.right - menuRect.width;
      const left = Math.min(Math.max(margin, rawLeft), maxLeft);

      const spaceBelow = vh - anchorRect.bottom - gap - margin;
      const spaceAbove = anchorRect.top - gap - margin;
      let top = anchorRect.bottom + gap;
      if (menuRect.height > spaceBelow && spaceAbove > spaceBelow) {
        top = Math.max(margin, anchorRect.top - menuRect.height - gap);
      } else {
        const maxTop = Math.max(margin, vh - menuRect.height - margin);
        top = Math.min(Math.max(margin, top), maxTop);
      }

      setCoords({ top, left, positioned: true });
    };

    updatePosition();
    const raf = window.requestAnimationFrame(updatePosition);
    return () => window.cancelAnimationFrame(raf);
  }, [open, anchorEl, children]);

  useEffect(() => {
    if (!open) return;

    const handleMouseDown = (e: MouseEvent) => {
      const target = e.target as Node | null;
      if (!target) return;
      if (menuRef.current?.contains(target)) return;
      if (anchorEl?.contains(target)) return;
      onCloseRef.current();
    };

    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        onCloseRef.current();
      }
    };

    const handleScroll = (e: Event) => {
      const target = e.target as Node | null;
      if (target && menuRef.current?.contains(target)) return;
      onCloseRef.current();
    };

    const handleResize = () => {
      onCloseRef.current();
    };

    document.addEventListener('mousedown', handleMouseDown);
    window.addEventListener('keydown', handleKeyDown);
    window.addEventListener('scroll', handleScroll, true);
    window.addEventListener('resize', handleResize);

    return () => {
      document.removeEventListener('mousedown', handleMouseDown);
      window.removeEventListener('keydown', handleKeyDown);
      window.removeEventListener('scroll', handleScroll, true);
      window.removeEventListener('resize', handleResize);
    };
  }, [open, anchorEl]);

  if (!open || !anchorEl || typeof document === 'undefined') {
    return null;
  }

  return createPortal(
    <div
      ref={menuRef}
      role="menu"
      onClick={(e) => e.stopPropagation()}
      style={{
        position: 'fixed',
        top: `${coords.top}px`,
        left: `${coords.left}px`,
        visibility: coords.positioned ? 'visible' : 'hidden',
      }}
      className={`${zIndexClass} ${widthClass} rounded-xl border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-900 shadow-xl py-1 text-xs text-slate-700 dark:text-slate-200`}
    >
      {children}
    </div>,
    document.body
  );
};
