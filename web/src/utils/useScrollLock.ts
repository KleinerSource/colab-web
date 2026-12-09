import { useEffect } from 'react';

interface SavedContainerStyle {
  el: HTMLElement;
  overflowY: string;
  paddingRight: string;
}

let activeLockCount = 0;
let savedHtmlOverflow = '';
let savedBodyOverflow = '';
let savedBodyPaddingRight = '';
let savedContainers: SavedContainerStyle[] = [];

function lockDocumentScroll() {
  if (typeof document === 'undefined' || typeof window === 'undefined') return;

  const docEl = document.documentElement;
  const body = document.body;

  savedHtmlOverflow = docEl.style.overflow;
  savedBodyOverflow = body.style.overflow;
  savedBodyPaddingRight = body.style.paddingRight;

  const containers = Array.from(
    document.querySelectorAll<HTMLElement>('[data-app-scroll-container="true"]')
  );
  savedContainers = containers.map((el) => ({
    el,
    overflowY: el.style.overflowY,
    paddingRight: el.style.paddingRight,
  }));

  const windowScrollbarWidth = window.innerWidth - docEl.clientWidth;
  if (windowScrollbarWidth > 0) {
    const baseBodyPadding = parseFloat(window.getComputedStyle(body).paddingRight) || 0;
    body.style.paddingRight = `${baseBodyPadding + windowScrollbarWidth}px`;
  }

  for (const { el } of savedContainers) {
    const elScrollbarWidth = el.offsetWidth - el.clientWidth;
    if (elScrollbarWidth > 0) {
      const basePadding = parseFloat(window.getComputedStyle(el).paddingRight) || 0;
      el.style.paddingRight = `${basePadding + elScrollbarWidth}px`;
    }
    el.style.overflowY = 'hidden';
  }

  docEl.style.overflow = 'hidden';
  body.style.overflow = 'hidden';
}

function unlockDocumentScroll() {
  if (typeof document === 'undefined') return;

  const docEl = document.documentElement;
  const body = document.body;

  docEl.style.overflow = savedHtmlOverflow;
  body.style.overflow = savedBodyOverflow;
  body.style.paddingRight = savedBodyPaddingRight;

  for (const { el, overflowY, paddingRight } of savedContainers) {
    if (el.isConnected) {
      el.style.overflowY = overflowY;
      el.style.paddingRight = paddingRight;
    }
  }
  savedContainers = [];
}

/**
 * Ref-counted scroll lock for modals and slide-over drawers.
 * Locks both window/document scrolling and `[data-app-scroll-container="true"]`
 * while preserving scrollbar width padding so layout does not jitter.
 */
export function useScrollLock(locked: boolean): void {
  useEffect(() => {
    if (!locked || typeof document === 'undefined') return;

    activeLockCount += 1;
    if (activeLockCount === 1) {
      lockDocumentScroll();
    }

    return () => {
      activeLockCount = Math.max(0, activeLockCount - 1);
      if (activeLockCount === 0) {
        unlockDocumentScroll();
      }
    };
  }, [locked]);
}
