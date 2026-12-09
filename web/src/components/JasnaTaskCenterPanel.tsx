import React, { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  AlertTriangle,
  CheckCircle2,
  Clock,
  Cloud,
  Copy,
  Edit3,
  FileText,
  GripVertical,
  HardDrive,
  Loader2,
  Monitor,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Rocket,
  RotateCcw,
  Send,
  Server,
  Square,
  Trash2,
  X,
} from 'lucide-react';
import type {
  AccountSummary,
  ManagedTask,
  SessionInfo,
  TaskPoolSnapshot,
} from '../types';
import { getSessionKey } from './AccountBadge';
import { TaskStageProgress } from './TaskStageProgress';
import { CardActionButton } from './ui/CardActionButton';
import {
  formatRuntimeHours,
  getSessionRuntimeStats,
  resolveSessionMaxRuntimeHours,
  type ColabRuntimeLimits,
  type SessionRuntimeStats,
} from '../utils/runtime';
import {
  formatCompactModelLabel,
  formatDispatchModeLabel,
  formatGPUSummary,
  formatInputSourceLabel,
  formatPctValue,
  formatTaskDuration,
  formatTaskTime,
  getNodeDropEligibility,
  getNodeReadinessBadge,
  getTaskStageMeta,
  isNodeLocalManagedTask,
  managedTaskToJasnaStatus,
  sortNodeCandidatesForOverview,
  sortRunningTasksForDisplay,
} from '../constants/jasna';
import {
  formatStorageCompactGB,
  formatStorageGB,
  isDiskStorageTarget,
  isSameMountPoint,
  resolveOutputDiskMount,
  resolveStorageDiskSummary,
  summarizeDisks,
  summarizeStorageTargets,
} from '../utils/storage';

interface JasnaTaskCenterPanelProps {
  taskPool: TaskPoolSnapshot | null;
  sessions: SessionInfo[];
  accounts?: AccountSummary[];
  colabRuntimeLimits?: ColabRuntimeLimits;
  loading?: boolean;
  busyTaskId?: string;
  togglingNodeKey?: string | null;
  cancellingDeployNodeKey?: string | null;
  onRefresh: () => void;
  onOpenCreate: () => void;
  onOpenBatchDeploy: () => void;
  onOpenNodeManage: (nodeKey: string) => void;
  onToggleNodeDispatch?: (nodeKey: string, disabled: boolean) => void | Promise<void>;
  onCancelNodeDeploy?: (nodeKey: string) => void | Promise<void>;
  onSelectTask: (task: ManagedTask) => void;
  onOpenLogs: (taskId: string) => void;
  onEditTask: (task: ManagedTask) => void;
  onCloneTask: (task: ManagedTask) => void;
  onReorderTasks: (taskIds: string[]) => void;
  onPauseTask: (task: ManagedTask) => void;
  onUnpauseTask: (task: ManagedTask) => void;
  onDispatchNow: (task: ManagedTask, targetNode?: string) => void;
  onAssignTaskNode?: (task: ManagedTask, targetNode: string) => void;
  onCancelTask: (task: ManagedTask) => void;
  onRetryTask: (
    task: ManagedTask,
    mode: 'redispatch' | 'resume_in_place',
    targetNode?: string,
  ) => void;
  onConfirmTask: (taskId: string, answer?: string) => void;
  onDeleteTask: (task: ManagedTask) => void;
  onOpenRcloneFiles?: (session: string) => void;
}

type HistoryFilter = 'all' | 'succeeded' | 'failed' | 'cancelled';

export const JasnaTaskCenterPanel: React.FC<JasnaTaskCenterPanelProps> = ({
  taskPool,
  sessions,
  accounts = [],
  colabRuntimeLimits,
  loading = false,
  busyTaskId = '',
  togglingNodeKey = null,
  cancellingDeployNodeKey = null,
  onRefresh,
  onOpenCreate,
  onOpenBatchDeploy,
  onOpenNodeManage,
  onToggleNodeDispatch,
  onCancelNodeDeploy,
  onSelectTask,
  onOpenLogs,
  onEditTask,
  onCloneTask,
  onReorderTasks,
  onPauseTask,
  onUnpauseTask,
  onDispatchNow,
  onAssignTaskNode,
  onCancelTask,
  onRetryTask,
  onConfirmTask,
  onDeleteTask,
}) => {
  const [historyFilter, setHistoryFilter] = useState<HistoryFilter>('all');
  const [historyNodeFilter, setHistoryNodeFilter] = useState<string>('all');
  const [dispatchPickerByTask, setDispatchPickerByTask] = useState<Record<string, string>>({});
  const [nowMs, setNowMs] = useState(() => Date.now());

  const tasks = taskPool?.tasks || [];
  const nodes = taskPool?.nodes || [];
  const summary = taskPool?.summary || {
    total: 0,
    pending: 0,
    paused: 0,
    dispatching: 0,
    running: 0,
    succeeded: 0,
    failed: 0,
    cancelled: 0,
    ready_nodes: 0,
    total_nodes: nodes.length || sessions.length,
    free_slots: 0,
  };

  const runningTasks = useMemo(
    () =>
      sortRunningTasksForDisplay(
        tasks.filter((t) => t.state === 'running' || t.state === 'dispatching'),
      ),
    [tasks],
  );

  const sessionMap = useMemo(() => {
    const map = new Map<string, SessionInfo>();
    for (const s of sessions) {
      map.set(getSessionKey(s), s);
      if ((!s.account_id || s.account_id === 'default') && s.name) {
        map.set(s.name, s);
      }
    }
    return map;
  }, [sessions]);

  useEffect(() => {
    const timer = window.setInterval(() => setNowMs(Date.now()), 30_000);
    return () => window.clearInterval(timer);
  }, []);

  const getColabReclaimStats = (nodeKey?: string): SessionRuntimeStats | null => {
    if (!nodeKey) return null;
    const sess = sessionMap.get(nodeKey);
    if (
      !sess ||
      !sess.created_at ||
      (sess.provider && sess.provider !== 'colab') ||
      sess.capabilities?.has_runtime_limit === false
    ) {
      return null;
    }
    return getSessionRuntimeStats(
      sess.created_at,
      nowMs,
      0,
      resolveSessionMaxRuntimeHours(sess, accounts, colabRuntimeLimits),
      sess.account_subscription_tier,
      colabRuntimeLimits,
    );
  };

  const renderReclaimBadge = (stats: SessionRuntimeStats, compactHeight = true) => {
    const toneCls =
      stats.inFinalCountdown || stats.level === 'critical'
        ? 'border-rose-500/35 bg-rose-500/15 text-rose-500 dark:text-rose-400'
        : stats.level === 'warning'
        ? 'border-amber-500/35 bg-amber-500/15 text-amber-600 dark:text-amber-400'
        : 'border-slate-300/80 dark:border-slate-700 bg-slate-100/80 dark:bg-slate-800/70 text-slate-600 dark:text-slate-300';
    return (
      <span
        title={`剩余 ${stats.remainingText} · 预计 ${stats.expiresAtText} 回收（上限 ${formatRuntimeHours(stats.maxRuntimeHours)}h）`}
        className={`inline-flex items-center justify-center gap-1 ${
          compactHeight ? 'h-5 px-1.5 rounded' : 'h-[22px] px-1.5 rounded'
        } border text-[10px] leading-none font-mono tabular-nums whitespace-nowrap shrink-0 ${toneCls}`}
      >
        <Trash2 className="w-2.5 h-2.5 shrink-0" />
        <span>{stats.remainingCompactText}</span>
      </span>
    );
  };

  const sortedNodes = useMemo(
    () => sortNodeCandidatesForOverview(nodes, runningTasks),
    [nodes, runningTasks],
  );

  const rawQueuedTasks = useMemo(
    () =>
      tasks
        .filter((t) => t.state === 'pending' || t.state === 'paused')
        .sort((a, b) => a.queue_order - b.queue_order),
    [tasks],
  );

  const [dragTaskId, setDragTaskId] = useState<string | null>(null);
  const [dragDraftOrder, setDragDraftOrder] = useState<string[] | null>(null);
  const [optimisticQueueOrder, setOptimisticQueueOrder] = useState<string[] | null>(null);
  const [dragPointerPos, setDragPointerPos] = useState<{ x: number; y: number } | null>(null);
  const [dragBoxSize, setDragBoxSize] = useState<{
    width: number;
    height: number;
    offsetX: number;
    offsetY: number;
  } | null>(null);
  const [dragHoverNodeKey, setDragHoverNodeKey] = useState<string | null>(null);
  const [hoveredNodeKey, setHoveredNodeKey] = useState<string | null>(null);
  const [hoveredTaskId, setHoveredTaskId] = useState<string | null>(null);
  const [nodeHoverPopoverPos, setNodeHoverPopoverPos] = useState<{
    top: number;
    left: number;
    positioned: boolean;
  }>({ top: 0, left: 0, positioned: false });
  const nodeHoverPopoverRef = useRef<HTMLDivElement | null>(null);

  const queuedCardRefs = useRef<Record<string, HTMLDivElement | null>>({});
  const nodeCardRefs = useRef<Record<string, HTMLDivElement | null>>({});
  const dragSessionRef = useRef<{
    taskId: string;
    initialOrder: string[];
    draftOrder: string[];
    startX: number;
    startY: number;
    offsetX: number;
    offsetY: number;
    width: number;
    height: number;
    active: boolean;
    startedFromHandle: boolean;
    hoveredNodeKey: string | null;
    lastPointerY: number;
  } | null>(null);
  const cleanupDragListenersRef = useRef<(() => void) | null>(null);
  const suppressCardClickRef = useRef(false);
  const onReorderTasksRef = useRef(onReorderTasks);
  onReorderTasksRef.current = onReorderTasks;
  const onAssignTaskNodeRef = useRef(onAssignTaskNode);
  onAssignTaskNodeRef.current = onAssignTaskNode;
  const sortedNodesRef = useRef(sortedNodes);
  sortedNodesRef.current = sortedNodes;
  const optimisticClearTimerRef = useRef<number | null>(null);
  const autoScrollRafRef = useRef<number | null>(null);

  const queuedOrderKey = rawQueuedTasks.map((t) => t.id).join(',');

  useEffect(() => {
    setOptimisticQueueOrder(null);
    if (optimisticClearTimerRef.current !== null) {
      window.clearTimeout(optimisticClearTimerRef.current);
      optimisticClearTimerRef.current = null;
    }
  }, [queuedOrderKey]);

  useEffect(() => {
    return () => {
      cleanupDragListenersRef.current?.();
      cleanupDragListenersRef.current = null;
      if (autoScrollRafRef.current !== null) {
        window.cancelAnimationFrame(autoScrollRafRef.current);
        autoScrollRafRef.current = null;
      }
      document.body.style.userSelect = '';
      if (optimisticClearTimerRef.current !== null) {
        window.clearTimeout(optimisticClearTimerRef.current);
        optimisticClearTimerRef.current = null;
      }
    };
  }, []);

  const displayedQueuedTasks = useMemo(() => {
    const order = dragDraftOrder || optimisticQueueOrder;
    if (!order || order.length === 0) return rawQueuedTasks;
    const byId = new Map(rawQueuedTasks.map((t) => [t.id, t]));
    const ordered: ManagedTask[] = [];
    for (const id of order) {
      const item = byId.get(id);
      if (item) {
        ordered.push(item);
        byId.delete(id);
      }
    }
    for (const t of rawQueuedTasks) {
      if (byId.has(t.id)) ordered.push(t);
    }
    return ordered;
  }, [rawQueuedTasks, dragDraftOrder, optimisticQueueOrder]);
  const displayedQueuedTasksRef = useRef(displayedQueuedTasks);
  displayedQueuedTasksRef.current = displayedQueuedTasks;

  const draggedTask = useMemo(
    () => (dragTaskId ? displayedQueuedTasks.find((t) => t.id === dragTaskId) ?? null : null),
    [dragTaskId, displayedQueuedTasks],
  );

  const runningTasksByNodeKey = useMemo(() => {
    const map = new Map<string, ManagedTask[]>();
    for (const node of sortedNodes) {
      const matched = runningTasks.filter(
        (t) =>
          t.assigned_node === node.node_key ||
          (Boolean(t.assigned_node) && Boolean(node.name) && t.assigned_node === node.name),
      );
      if (matched.length > 0) {
        map.set(node.node_key, matched);
      }
    }
    return map;
  }, [sortedNodes, runningTasks]);

  const activeHoveredTask = useMemo(
    () => (!draggedTask && hoveredTaskId ? runningTasks.find((t) => t.id === hoveredTaskId) ?? null : null),
    [draggedTask, hoveredTaskId, runningTasks],
  );

  const linkedNodeFromHoveredTask = useMemo(() => {
    const assigned = activeHoveredTask?.assigned_node;
    if (!assigned) return null;
    return (
      sortedNodes.find(
        (n) => n.node_key === assigned || (Boolean(n.name) && n.name === assigned),
      ) ?? null
    );
  }, [activeHoveredTask, sortedNodes]);

  const activeHoveredNode = useMemo(
    () => (!draggedTask && hoveredNodeKey ? sortedNodes.find((n) => n.node_key === hoveredNodeKey) ?? null : null),
    [draggedTask, hoveredNodeKey, sortedNodes],
  );

  const hoveredNodeTasks = useMemo(
    () => (activeHoveredNode ? runningTasksByNodeKey.get(activeHoveredNode.node_key) ?? [] : []),
    [activeHoveredNode, runningTasksByNodeKey],
  );

  const hoveredNodeTaskIdSet = useMemo(
    () => new Set(hoveredNodeTasks.map((t) => t.id)),
    [hoveredNodeTasks],
  );

  const hasNodeHoverLink = Boolean(activeHoveredNode && hoveredNodeTasks.length > 0);
  const hasTaskHoverLink = Boolean(linkedNodeFromHoveredTask);

  useEffect(() => {
    if (!draggedTask) return;
    setHoveredNodeKey(null);
    setHoveredTaskId(null);
  }, [draggedTask]);

  useEffect(() => {
    if (!hasNodeHoverLink) return;
    const clearHover = () => setHoveredNodeKey(null);
    window.addEventListener('scroll', clearHover, true);
    window.addEventListener('resize', clearHover);
    return () => {
      window.removeEventListener('scroll', clearHover, true);
      window.removeEventListener('resize', clearHover);
    };
  }, [hasNodeHoverLink]);

  useLayoutEffect(() => {
    if (!hasNodeHoverLink || !activeHoveredNode) {
      setNodeHoverPopoverPos({ top: 0, left: 0, positioned: false });
      return;
    }
    const anchorEl = nodeCardRefs.current[activeHoveredNode.node_key];
    if (!anchorEl || !anchorEl.isConnected) return;

    const updatePos = () => {
      const popEl = nodeHoverPopoverRef.current;
      if (!anchorEl.isConnected || !popEl) return;
      const anchorRect = anchorEl.getBoundingClientRect();
      const popRect = popEl.getBoundingClientRect();
      const vw = window.innerWidth;
      const vh = window.innerHeight;
      const margin = 8;
      const gap = 8;

      const maxLeft = Math.max(margin, vw - popRect.width - margin);
      const left = Math.min(Math.max(margin, anchorRect.left), maxLeft);

      const spaceBelow = vh - anchorRect.bottom - gap - margin;
      const spaceAbove = anchorRect.top - gap - margin;
      let top = anchorRect.bottom + gap;
      if (popRect.height > spaceBelow && spaceAbove > spaceBelow) {
        top = Math.max(margin, anchorRect.top - popRect.height - gap);
      } else {
        const maxTop = Math.max(margin, vh - popRect.height - margin);
        top = Math.min(Math.max(margin, top), maxTop);
      }

      setNodeHoverPopoverPos({ top, left, positioned: true });
    };

    updatePos();
    const raf = window.requestAnimationFrame(updatePos);
    return () => window.cancelAnimationFrame(raf);
  }, [hasNodeHoverLink, activeHoveredNode, hoveredNodeTasks.length]);

  const historyTasks = useMemo(() => {
    return tasks
      .filter((t) => {
        if (t.state !== 'succeeded' && t.state !== 'failed' && t.state !== 'cancelled') {
          return false;
        }
        if (historyFilter !== 'all' && t.state !== historyFilter) return false;
        if (historyNodeFilter !== 'all' && t.assigned_node !== historyNodeFilter) return false;
        return true;
      })
      .sort((a, b) => (b.finished_at || b.updated_at).localeCompare(a.finished_at || a.updated_at));
  }, [tasks, historyFilter, historyNodeFilter]);

  const historyNodes = useMemo(() => {
    const map = new Map<string, string>();
    tasks.forEach((t) => {
      if (t.assigned_node) {
        map.set(t.assigned_node, t.assigned_node_name || t.assigned_node);
      }
    });
    return Array.from(map.entries());
  }, [tasks]);

  const findHoveredQueuedTaskId = (x: number, y: number, order: string[]): string | null => {
    for (const id of order) {
      const el = queuedCardRefs.current[id];
      if (!el) continue;
      const rect = el.getBoundingClientRect();
      if (x >= rect.left - 6 && x <= rect.right + 6 && y >= rect.top - 6 && y <= rect.bottom + 6) {
        return id;
      }
    }
    return null;
  };

  const findHoveredNodeKey = (x: number, y: number): string | null => {
    for (const n of sortedNodesRef.current) {
      const el = nodeCardRefs.current[n.node_key];
      if (!el) continue;
      const rect = el.getBoundingClientRect();
      if (x >= rect.left - 4 && x <= rect.right + 4 && y >= rect.top - 4 && y <= rect.bottom + 4) {
        return n.node_key;
      }
    }
    return null;
  };

  const canDragQueuedTask = (mt: ManagedTask): boolean =>
    displayedQueuedTasks.length > 1 ||
    (Boolean(onAssignTaskNode) && sortedNodes.some((n) => getNodeDropEligibility(n, mt).eligible));

  const startQueuedPointerDrag = (
    e: React.PointerEvent,
    taskId: string,
    fromHandle: boolean,
  ) => {
    const targetTask = displayedQueuedTasks.find((t) => t.id === taskId);
    if ((e.pointerType === 'mouse' && e.button !== 0) || !targetTask || !canDragQueuedTask(targetTask)) {
      return;
    }
    if (!fromHandle) {
      const targetEl = e.target as HTMLElement | null;
      if (targetEl?.closest('button, a, input, select, textarea, [data-no-drag="true"]')) {
        return;
      }
    }
    const cardEl = queuedCardRefs.current[taskId];
    if (!cardEl) return;

    cleanupDragListenersRef.current?.();
    cleanupDragListenersRef.current = null;

    const rect = cardEl.getBoundingClientRect();
    const initialOrder = displayedQueuedTasks.map((t) => t.id);
    const offsetX = e.clientX - rect.left;
    const offsetY = e.clientY - rect.top;

    if (fromHandle) {
      e.preventDefault();
      e.stopPropagation();
    }

    dragSessionRef.current = {
      taskId,
      initialOrder,
      draftOrder: initialOrder,
      startX: e.clientX,
      startY: e.clientY,
      offsetX,
      offsetY,
      width: rect.width,
      height: rect.height,
      active: fromHandle,
      startedFromHandle: fromHandle,
      hoveredNodeKey: null,
      lastPointerY: e.clientY,
    };

    const runAutoScroll = () => {
      const cur = dragSessionRef.current;
      if (!cur || !cur.active) {
        autoScrollRafRef.current = null;
        return;
      }
      const edgeThreshold = 72;
      const y = cur.lastPointerY;
      if (y < edgeThreshold) {
        const delta = Math.max(4, Math.round(((edgeThreshold - y) / edgeThreshold) * 16));
        window.scrollBy(0, -delta);
      } else if (y > window.innerHeight - edgeThreshold) {
        const delta = Math.max(4, Math.round(((y - (window.innerHeight - edgeThreshold)) / edgeThreshold) * 16));
        window.scrollBy(0, delta);
      }
      autoScrollRafRef.current = window.requestAnimationFrame(runAutoScroll);
    };

    if (fromHandle) {
      suppressCardClickRef.current = true;
      document.body.style.userSelect = 'none';
      setDragTaskId(taskId);
      setDragDraftOrder(initialOrder);
      setDragPointerPos({ x: e.clientX, y: e.clientY });
      setDragBoxSize({ width: rect.width, height: rect.height, offsetX, offsetY });
      setDragHoverNodeKey(null);
      if (autoScrollRafRef.current === null) {
        autoScrollRafRef.current = window.requestAnimationFrame(runAutoScroll);
      }
    }

    const finishDrag = (cancelled: boolean) => {
      const current = dragSessionRef.current;
      cleanupDragListenersRef.current?.();
      cleanupDragListenersRef.current = null;
      if (autoScrollRafRef.current !== null) {
        window.cancelAnimationFrame(autoScrollRafRef.current);
        autoScrollRafRef.current = null;
      }
      dragSessionRef.current = null;
      document.body.style.userSelect = '';
      setDragTaskId(null);
      setDragPointerPos(null);
      setDragBoxSize(null);
      setDragHoverNodeKey(null);

      if (!current || !current.active) {
        setDragDraftOrder(null);
        suppressCardClickRef.current = false;
        return;
      }

      window.setTimeout(() => {
        suppressCardClickRef.current = false;
      }, 0);

      if (!cancelled && current.hoveredNodeKey) {
        setDragDraftOrder(null);
        const dropTask = displayedQueuedTasksRef.current.find((t) => t.id === current.taskId);
        const dropNode = sortedNodesRef.current.find((n) => n.node_key === current.hoveredNodeKey);
        if (dropTask && dropNode && onAssignTaskNodeRef.current) {
          const elig = getNodeDropEligibility(dropNode, dropTask);
          if (elig.eligible && !elig.alreadyAssigned) {
            setDispatchPickerByTask((prev) => {
              const next = { ...prev };
              delete next[dropTask.id];
              return next;
            });
            onAssignTaskNodeRef.current(dropTask, dropNode.node_key);
          }
        }
        return;
      }

      const changed =
        !cancelled && current.draftOrder.some((id, i) => id !== current.initialOrder[i]);
      if (changed) {
        setOptimisticQueueOrder(current.draftOrder);
        if (optimisticClearTimerRef.current !== null) {
          window.clearTimeout(optimisticClearTimerRef.current);
        }
        optimisticClearTimerRef.current = window.setTimeout(() => {
          optimisticClearTimerRef.current = null;
          setOptimisticQueueOrder(null);
        }, 3000);
        setDragDraftOrder(null);
        onReorderTasksRef.current(current.draftOrder);
      } else {
        setDragDraftOrder(null);
      }
    };

    const onPointerMove = (ev: PointerEvent) => {
      const current = dragSessionRef.current;
      if (!current) return;
      current.lastPointerY = ev.clientY;
      if (!current.active) {
        if (Math.hypot(ev.clientX - current.startX, ev.clientY - current.startY) < 6) {
          return;
        }
        current.active = true;
        suppressCardClickRef.current = true;
        document.body.style.userSelect = 'none';
        setDragTaskId(current.taskId);
        setDragDraftOrder(current.draftOrder);
        setDragBoxSize({
          width: current.width,
          height: current.height,
          offsetX: current.offsetX,
          offsetY: current.offsetY,
        });
        if (autoScrollRafRef.current === null) {
          autoScrollRafRef.current = window.requestAnimationFrame(runAutoScroll);
        }
      }

      setDragPointerPos({ x: ev.clientX, y: ev.clientY });

      const hoveredNode = findHoveredNodeKey(ev.clientX, ev.clientY);
      if (hoveredNode) {
        if (current.hoveredNodeKey !== hoveredNode) {
          current.hoveredNodeKey = hoveredNode;
          setDragHoverNodeKey(hoveredNode);
        }
        return;
      }
      if (current.hoveredNodeKey !== null) {
        current.hoveredNodeKey = null;
        setDragHoverNodeKey(null);
      }

      if (current.initialOrder.length > 1) {
        const hoveredId = findHoveredQueuedTaskId(ev.clientX, ev.clientY, current.draftOrder);
        if (hoveredId && hoveredId !== current.taskId) {
          const fromIdx = current.draftOrder.indexOf(current.taskId);
          const toIdx = current.draftOrder.indexOf(hoveredId);
          if (fromIdx >= 0 && toIdx >= 0 && fromIdx !== toIdx) {
            const next = [...current.draftOrder];
            const [moved] = next.splice(fromIdx, 1);
            next.splice(toIdx, 0, moved);
            current.draftOrder = next;
            setDragDraftOrder(next);
          }
        }
      }
    };

    const onPointerUp = () => finishDrag(false);
    const onPointerCancel = () => finishDrag(true);
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        finishDrag(true);
      }
    };

    window.addEventListener('pointermove', onPointerMove, { passive: true });
    window.addEventListener('pointerup', onPointerUp);
    window.addEventListener('pointercancel', onPointerCancel);
    window.addEventListener('keydown', onKeyDown);

    cleanupDragListenersRef.current = () => {
      window.removeEventListener('pointermove', onPointerMove);
      window.removeEventListener('pointerup', onPointerUp);
      window.removeEventListener('pointercancel', onPointerCancel);
      window.removeEventListener('keydown', onKeyDown);
    };
  };

  const renderQueuedCardContent = (mt: ManagedTask, idx: number, isOverlay = false) => {
    const readyList = readyNodesForMode(mt.spec.mode);
    const selectedTarget = dispatchPickerByTask[mt.id] ?? mt.dispatch.target_node ?? '';
    return (
      <>
        <div className="space-y-1.5 min-w-0">
          <div className="flex items-center justify-between gap-2">
            <div className="min-w-0 flex items-center gap-1.5">
              {canDragQueuedTask(mt) && (
                <span
                  role="button"
                  aria-label="拖拽调整队列顺序或分配至就绪节点"
                  title="按住拖拽排序，或直接拖到上方就绪节点分配"
                  onPointerDown={
                    isOverlay ? undefined : (e) => startQueuedPointerDrag(e, mt.id, true)
                  }
                  onClick={(e) => e.stopPropagation()}
                  className="p-0.5 -ml-0.5 rounded text-slate-400 hover:text-amber-400 hover:bg-amber-500/10 cursor-grab active:cursor-grabbing touch-none shrink-0"
                >
                  <GripVertical className="w-3.5 h-3.5" />
                </span>
              )}
              <span className="font-mono text-[11px] leading-none text-amber-500 dark:text-amber-400 font-semibold shrink-0">
                #{idx + 1}
              </span>
              <span className="font-semibold text-xs leading-5 truncate" title={mt.title}>
                {mt.title}
              </span>
            </div>
            {(() => {
              const waitReason = (mt.wait_reason || '').trim();
              const isErrorPaused = mt.state === 'paused' && Boolean((mt.error || '').trim());
              const badgeClass = `inline-flex items-center justify-center gap-1 h-5 px-1.5 rounded border text-[10px] leading-none whitespace-nowrap ${
                isErrorPaused
                  ? 'border-rose-500/35 bg-rose-500/15 text-rose-700 dark:text-rose-400'
                  : mt.state === 'paused'
                    ? 'border-slate-300 dark:border-slate-600/40 bg-slate-200 dark:bg-slate-800 text-slate-700 dark:text-slate-300'
                    : 'border-amber-500/30 bg-amber-500/15 text-amber-700 dark:text-amber-400'
              }`;
              const badgeLabel = isErrorPaused ? '重试失败已暂停' : mt.state === 'paused' ? '已暂停' : '等待调度';
              if (!waitReason) {
                return (
                  <span className={`${badgeClass} shrink-0`}>
                    {isErrorPaused && <AlertTriangle className="w-2.5 h-2.5 shrink-0" />}
                    <span>{badgeLabel}</span>
                  </span>
                );
              }
              const colonIdx = waitReason.indexOf('：');
              const hasNodeReasons = waitReason.includes('；') || colonIdx > 0;
              const header = colonIdx > 0 ? waitReason.slice(0, colonIdx) : '';
              const detailRaw = colonIdx > 0 ? waitReason.slice(colonIdx + 1) : waitReason;
              const reasonItems = detailRaw
                .split('；')
                .map((s) => s.trim())
                .filter(Boolean);
              return (
                <div className="relative group/wait shrink-0" tabIndex={0} data-no-drag="true">
                  <span className={`${badgeClass} cursor-help`}>
                    {(mt.state !== 'paused' || isErrorPaused) && <AlertTriangle className="w-2.5 h-2.5 shrink-0" />}
                    <span>{badgeLabel}</span>
                  </span>
                  <div
                    role="tooltip"
                    onClick={(e) => e.stopPropagation()}
                    className="pointer-events-none opacity-0 invisible group-hover/wait:opacity-100 group-hover/wait:visible group-focus-within/wait:opacity-100 group-focus-within/wait:visible transition-opacity duration-150 absolute right-0 bottom-full mb-2 z-30 w-72 sm:w-80 max-w-[calc(100vw-3rem)] rounded-xl border border-amber-500/40 bg-slate-950/95 text-slate-100 shadow-xl p-2.5 text-[11px] leading-relaxed whitespace-normal break-words"
                  >
                    {hasNodeReasons && reasonItems.length > 1 ? (
                      <div className="space-y-1">
                        {header && (
                          <div className="font-semibold text-amber-300">{header}</div>
                        )}
                        <ul className="space-y-0.5 text-slate-200">
                          {reasonItems.map((item, rIdx) => (
                            <li key={rIdx} className="flex items-start gap-1.5">
                              <span className="text-amber-400 shrink-0">•</span>
                              <span>{item}</span>
                            </li>
                          ))}
                        </ul>
                      </div>
                    ) : (
                      <div>{waitReason}</div>
                    )}
                  </div>
                </div>
              );
            })()}
          </div>

          <div className="flex flex-wrap items-center gap-1">
            <span className="inline-flex items-center justify-center h-5 px-1.5 rounded border border-sky-500/30 bg-sky-500/10 text-sky-700 dark:text-sky-400 text-[10px] leading-none whitespace-nowrap">
              {formatDispatchModeLabel(mt.dispatch.mode)}
              {mt.dispatch.mode === 'pinned' && mt.dispatch.target_node
                ? ` (${nodes.find((n) => n.node_key === mt.dispatch.target_node)?.name || mt.dispatch.target_node})`
                : ''}
            </span>
            <span className="inline-flex items-center justify-center h-5 px-1.5 rounded border border-slate-300 dark:border-slate-700 bg-slate-100 dark:bg-slate-900 text-slate-600 dark:text-slate-400 text-[10px] leading-none whitespace-nowrap">
              {formatInputSourceLabel(mt.input_source)}
            </span>
            <span
              className={`inline-flex items-center justify-center h-5 px-1.5 rounded border text-[10px] leading-none whitespace-nowrap ${
                mt.spec.mode === 'trial'
                  ? 'border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400'
                  : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
              }`}
            >
              {mt.spec.mode === 'trial' ? '试用测速' : '正式修复'}
            </span>
            <span className="inline-flex items-center justify-center h-5 px-1.5 rounded border border-indigo-500/30 bg-indigo-500/10 text-indigo-600 dark:text-indigo-300 text-[10px] leading-none whitespace-nowrap">
              {formatCompactModelLabel(mt.spec.model, mt.spec.model_label)}
            </span>
          </div>
          {mt.state === 'paused' && (mt.error || '').trim() && (
            <div
              className="text-[11px] leading-snug text-rose-600 dark:text-rose-400 bg-rose-500/10 border border-rose-500/20 rounded-lg px-2 py-1 line-clamp-2 break-all"
              title={mt.error}
            >
              {mt.error}
            </div>
          )}
        </div>

        <div
          data-no-drag="true"
          className={`flex items-center justify-between gap-1.5 pt-2 border-t border-slate-200/70 dark:border-slate-800/80 ${
            isOverlay ? 'pointer-events-none' : ''
          }`}
          onClick={(e) => e.stopPropagation()}
        >
          <div className="flex items-center gap-1 min-w-0">
            {readyList.length > 0 && !isNodeLocalManagedTask(mt) ? (
              <div className="inline-flex items-center gap-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-1.5 py-0.5 min-w-0">
                <select
                  value={selectedTarget}
                  onChange={(e) =>
                    setDispatchPickerByTask((prev) => ({
                      ...prev,
                      [mt.id]: e.target.value,
                    }))
                  }
                  className="bg-white dark:bg-slate-900 text-[10px] text-slate-700 dark:text-slate-200 focus:outline-none max-w-[92px] truncate rounded px-0.5"
                >
                  <option value="">自动选点</option>
                  {readyList.map((n) => {
                    const hardLimit = Math.min(3, Math.max(1, n.max_concurrent || 3));
                    const isFull = n.active_slots >= hardLimit;
                    const suffix = isFull
                      ? ` (已满 ${n.active_slots}/${hardLimit})`
                      : n.free_slots === 0
                        ? ` (手动并行 ${n.active_slots}/${hardLimit})`
                        : ` (余 ${n.free_slots} 槽)`;
                    return (
                      <option key={n.node_key} value={n.node_key} disabled={isFull}>
                        {n.name}
                        {suffix}
                      </option>
                    );
                  })}
                </select>
                <button
                  type="button"
                  disabled={busyTaskId === mt.id}
                  onClick={() => onDispatchNow(mt, selectedTarget || undefined)}
                  className="inline-flex items-center justify-center h-5 px-1.5 rounded bg-emerald-500/20 text-emerald-600 dark:text-emerald-400 hover:bg-emerald-500/30 text-[10px] leading-none font-medium cursor-pointer shrink-0"
                >
                  派发
                </button>
              </div>
            ) : readyList.some((n) => n.node_key === mt.dispatch.target_node) ? (
              <CardActionButton
                tone="emerald"
                disabled={busyTaskId === mt.id}
                onClick={() => onDispatchNow(mt)}
                icon={<Play className="w-3 h-3 fill-current shrink-0" />}
              >
                立即派发
              </CardActionButton>
            ) : (
              <div />
            )}
          </div>

          <div className="flex items-center gap-1 shrink-0">
            {mt.state === 'paused' ? (
              <CardActionButton
                tone="emerald"
                iconOnly
                disabled={busyTaskId === mt.id}
                onClick={() => onUnpauseTask(mt)}
                title="恢复"
                aria-label="恢复"
                icon={<Play className="w-3 h-3 fill-current shrink-0" />}
              />
            ) : (
              <CardActionButton
                tone="amber"
                iconOnly
                disabled={busyTaskId === mt.id}
                onClick={() => onPauseTask(mt)}
                title="暂停"
                aria-label="暂停"
                icon={<Pause className="w-3 h-3 shrink-0" />}
              />
            )}
            <CardActionButton
              tone="sky"
              iconOnly
              onClick={() => onEditTask(mt)}
              title="编辑"
              aria-label="编辑"
              icon={<Edit3 className="w-3 h-3 shrink-0" />}
            />
            <CardActionButton
              tone="rose"
              iconOnly
              disabled={busyTaskId === mt.id}
              onClick={() => onCancelTask(mt)}
              title="取消任务"
              aria-label="取消任务"
              icon={<X className="w-3 h-3 shrink-0" />}
            />
          </div>
        </div>
      </>
    );
  };

  const readyNodesForMode = (mode: string) =>
    nodes.filter((n) => (mode === 'trial' ? n.eligible_for_trial : n.eligible_for_run));

  return (
    <div className="space-y-4">
      {/* Top Action & Summary Bar */}
      <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-4 flex flex-col lg:flex-row lg:items-center justify-between gap-3">
        <div className="space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm font-bold">本地中央任务池 · 多节点自动调度</span>
            <span className="inline-flex items-center justify-center h-5 px-2 rounded-full border border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400 text-[11px] leading-none font-mono whitespace-nowrap">
              就绪节点 {summary.ready_nodes}/{summary.total_nodes}
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-2 text-xs text-slate-600 dark:text-slate-400">
            <span>运行中 {summary.running + summary.dispatching}</span>
            <span>/</span>
            <span>待调度 {summary.pending + summary.paused}</span>
            <span>/</span>
            <span className="text-emerald-600 dark:text-emerald-400">已完成 {summary.succeeded}</span>
            <span>/</span>
            <span className={summary.failed > 0 ? 'text-rose-600 dark:text-rose-400' : ''}>
              失败 {summary.failed}
            </span>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={onRefresh}
            className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl border border-slate-300 dark:border-slate-700 hover:bg-slate-100 dark:hover:bg-slate-800 text-xs font-medium cursor-pointer"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${loading ? 'animate-spin' : ''}`} />
            刷新状态
          </button>
          <button
            type="button"
            onClick={onOpenBatchDeploy}
            className="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl border border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300 hover:bg-amber-500/20 text-xs font-semibold cursor-pointer"
          >
            <Rocket className="w-3.5 h-3.5" />
            {(() => {
              const pendingCnt = nodes.filter(
                (n) => n.online && n.overview_ready && !n.jasna_installed,
              ).length;
              return pendingCnt > 0 ? `批量部署 Jasna (${pendingCnt})` : '批量部署 Jasna';
            })()}
          </button>
          <button
            type="button"
            onClick={onOpenCreate}
            className="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold cursor-pointer shadow-sm"
          >
            <Plus className="w-4 h-4" />
            发布任务
          </button>
        </div>
      </div>

      {/* Node Readiness Strip */}
      <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-4 space-y-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="text-xs font-semibold text-slate-700 dark:text-slate-300 flex flex-wrap items-center gap-1.5">
            <Server className="w-3.5 h-3.5 text-emerald-600 dark:text-emerald-400" />
            <span>算力节点概览</span>
            {linkedNodeFromHoveredTask && (
              <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full border border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 text-[10px] font-medium">
                已定位节点：{linkedNodeFromHoveredTask.name}
              </span>
            )}
          </div>
          <span
            className={`text-[11px] transition-colors ${
              draggedTask
                ? 'text-emerald-500 dark:text-emerald-400 font-medium'
                : 'text-slate-500'
            }`}
          >
            {draggedTask
              ? '将任务卡片拖放到高亮的「已就绪」节点上松手，即可将任务指定给该节点'
              : '支持将下方队列卡片直接拖到就绪节点分配目标节点；未部署 / 未激活 / 暂停节点不可调度'}
          </span>
        </div>
        {nodes.length === 0 ? (
          <div className="text-xs text-slate-500 py-2">
            暂无算力节点，仍可先发布任务保存在本地队列，待创建或连接节点后自动分配执行。
          </div>
        ) : (
          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 2xl:grid-cols-5 gap-2.5">
            {sortedNodes.map((node) => {
              const badge = getNodeReadinessBadge(node);
              const gpuText = formatGPUSummary(node.gpus);
              const gpuList = node.gpus || [];
              const gpuUtilPct =
                gpuList.length > 0
                  ? Math.min(
                      100,
                      Math.max(
                        0,
                        Math.round(
                          gpuList.reduce((acc, g) => acc + (g.util_percent || 0), 0) / gpuList.length,
                        ),
                      ),
                    )
                  : 0;
              const gpuMemUsedGB = gpuList.reduce((acc, g) => acc + Math.max(0, g.mem_used_mb || 0), 0) / 1024;
              const gpuMemTotalGB = gpuList.reduce((acc, g) => acc + Math.max(0, g.mem_total_mb || 0), 0) / 1024;
              const gpuMemPct =
                gpuMemTotalGB > 0 ? Math.min(100, Math.round((gpuMemUsedGB / gpuMemTotalGB) * 100)) : 0;
              const isDeploying =
                node.deploy_busy ||
                node.deploy_stage === 'queued' ||
                node.deploy_stage === 'deploying';
              const deployPct = Math.max(0, Math.min(100, Math.round(node.deploy_progress || 0)));
              const deployFailed = node.deploy_stage === 'failed';
              const nodeRunningCount = Math.max(
                node.running_task_count ?? 0,
                node.active_slots ?? 0,
                runningTasks.filter(
                  (t) =>
                    t.assigned_node === node.node_key &&
                    t.stage !== 'waiting' &&
                    !(t.stage === 'uploading' || (t.stage === 'retrying' && t.last_stage === 'uploading')),
                ).length,
              );
              const isRunningRepair =
                node.online && node.overview_ready && node.jasna_installed && !isDeploying && nodeRunningCount > 0;
              const isFullLoad = node.eligible_for_run && (node.free_slots ?? 0) <= 0;
              const runningLabel =
                node.running_task_label ||
                (nodeRunningCount > 1 ? `修复中 (${nodeRunningCount})` : '修复中');
              const isManuallyDisabled = Boolean(node.dispatch_disabled);
              const isTogglingNode = togglingNodeKey === node.node_key;
              const isPaused = badge.label === '暂停';
              const badgeTooltip =
                badge.label === '已停用'
                  ? node.ineligible_reasons?.[0] || '节点已手动停用（停止接收新任务）'
                  : badge.label === '暂停'
                  ? node.colab_dispatch_block_reason ||
                    node.ineligible_reasons?.[0] ||
                    '剩余时间不足，暂停派发新任务'
                  : badge.label === '未就绪'
                  ? node.ineligible_reasons?.join('；') || '节点暂未就绪'
                  : badge.label === '满负荷'
                  ? node.ineligible_reasons?.join('；') || '算力满负荷'
                  : undefined;
              const showExtraReason =
                !isDeploying &&
                !deployFailed &&
                !isPaused &&
                !isManuallyDisabled &&
                !node.colab_dispatch_blocked &&
                ((!node.eligible_for_run && badge.label === '未就绪') ||
                  (badge.label === '满负荷' && !isRunningRepair)) &&
                Boolean(node.ineligible_reasons && node.ineligible_reasons.length > 0);
              const diskSummary = summarizeDisks(
                node.disks,
                node.disk_used_gb || 0,
                node.disk_total_gb || 0,
                node.disk_free_gb || 0,
              );
              const hasMultiDisk = diskSummary.count > 1;
              const displayDiskFreeGB = hasMultiDisk
                ? diskSummary.totalFreeGB
                : diskSummary.totalFreeGB || node.disk_free_gb || 0;
              const displayDiskTotalGB = hasMultiDisk
                ? diskSummary.totalSizeGB
                : diskSummary.totalSizeGB || node.disk_total_gb || 0;
              const isDiskLow =
                (node.disk_free_gb > 0 && node.disk_free_gb < 10) ||
                (displayDiskTotalGB > 0 && diskSummary.totalPct >= 85);
              const storageTargets = summarizeStorageTargets(node.storage_targets, node.rclone_quota);
              const matchedSession = sessions.find((s) => getSessionKey(s) === node.node_key);
              const outputDiskMount = resolveOutputDiskMount(
                node.output_dir || matchedSession?.output_dir,
                diskSummary.disks,
                matchedSession?.user,
              );
              const diskTooltip = hasMultiDisk
                ? diskSummary.disks
                    .map((d) => {
                      const matchedUpload = isDiskStorageTarget(d.mount_point, storageTargets);
                      const isOutputStorage = isSameMountPoint(d.mount_point, outputDiskMount);
                      const tags: string[] = [];
                      if (d.is_primary) tags.push('工作盘');
                      else if (d.mount_point === '/') tags.push('系统盘');
                      if (isOutputStorage) tags.push('存储盘');
                      if (matchedUpload) tags.push('上传盘');
                      const tagText = tags.length > 0 ? ` (${tags.join(' · ')})` : '';
                      return `${d.mount_point}${tagText}: 已用 ${formatStorageGB(d.used_gb)} / ${formatStorageGB(d.total_gb)} · 剩 ${formatStorageGB(d.free_gb)}`;
                    })
                    .join('\n')
                : displayDiskTotalGB > 0
                ? `已用 ${formatStorageGB(diskSummary.totalUsedGB)} / 总计 ${formatStorageGB(displayDiskTotalGB)} · 剩余可用 ${formatStorageGB(displayDiskFreeGB)}`
                : displayDiskFreeGB > 0
                ? `剩余可用 ${formatStorageGB(displayDiskFreeGB)}`
                : undefined;
              const diskTotalLabel =
                displayDiskTotalGB > 0
                  ? formatStorageCompactGB(displayDiskTotalGB)
                  : displayDiskFreeGB > 0
                  ? formatStorageCompactGB(displayDiskFreeGB)
                  : '--';
              const uploadMode = (node.upload_mode || '').trim().toLowerCase();
              const uploadDisabled = node.auto_upload === false || uploadMode === 'none';
              const showUploadTargets = !uploadDisabled && storageTargets.length > 0;
              const fallbackStorageDisk = !showUploadTargets
                ? resolveStorageDiskSummary(
                    diskSummary,
                    outputDiskMount,
                    node.output_dir || matchedSession?.output_dir,
                  )
                : null;
              const dropEligibility = draggedTask ? getNodeDropEligibility(node, draggedTask) : null;
              const isDropHovered = Boolean(draggedTask && dragHoverNodeKey === node.node_key);
              const isLinkedTargetByTaskHover = linkedNodeFromHoveredTask?.node_key === node.node_key;
              const isDimmedByTaskHover = !dropEligibility && hasTaskHoverLink && !isLinkedTargetByTaskHover;
              const isSelfNodeWithTaskHover =
                !dropEligibility && hasNodeHoverLink && activeHoveredNode?.node_key === node.node_key;
              const dropCardClass = !dropEligibility
                ? isLinkedTargetByTaskHover || isSelfNodeWithTaskHover
                  ? 'border-emerald-500/70 dark:border-emerald-400/70 ring-1 ring-emerald-500/35 dark:ring-emerald-400/35 bg-emerald-500/[0.05] dark:bg-emerald-500/[0.07]'
                  : `${
                      isDeploying
                        ? 'border-sky-500/40'
                        : deployFailed && !node.jasna_installed
                        ? 'border-rose-500/40'
                        : isManuallyDisabled
                        ? 'border-rose-500/35'
                        : isRunningRepair
                        ? 'border-emerald-500/45'
                        : isFullLoad
                        ? 'border-amber-500/35'
                        : isPaused
                        ? 'border-amber-500/30'
                        : 'border-slate-200 dark:border-slate-800'
                    } bg-slate-50/70 dark:bg-slate-950/60 hover:border-emerald-500/40 ${
                      isDimmedByTaskHover ? 'opacity-75' : ''
                    }`
                : isDropHovered && dropEligibility.eligible
                ? 'border-emerald-400 ring-2 ring-emerald-400/75 bg-emerald-500/15 scale-[1.015] shadow-lg shadow-emerald-500/15'
                : dropEligibility.eligible
                ? 'border-dashed border-emerald-400/70 ring-1 ring-emerald-400/35 bg-emerald-500/[0.06]'
                : isDropHovered
                ? 'border-rose-400/70 ring-1 ring-rose-400/45 bg-rose-500/10 opacity-85'
                : 'border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 opacity-55';
              const hasNodeRunningPreview = (runningTasksByNodeKey.get(node.node_key)?.length ?? 0) > 0;
              return (
                <div
                  key={node.node_key}
                  ref={(el) => {
                    nodeCardRefs.current[node.node_key] = el;
                  }}
                  role="button"
                  tabIndex={0}
                  onMouseEnter={() => {
                    if (!draggedTask) setHoveredNodeKey(node.node_key);
                  }}
                  onMouseLeave={() =>
                    setHoveredNodeKey((prev) => (prev === node.node_key ? null : prev))
                  }
                  onClick={() => onOpenNodeManage(node.node_key)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' || e.key === ' ') {
                      e.preventDefault();
                      onOpenNodeManage(node.node_key);
                    }
                  }}
                  title={
                    node.deploy_error
                      ? node.deploy_error
                      : node.ineligible_reasons && node.ineligible_reasons.length > 0
                      ? node.ineligible_reasons.join('；')
                      : hasNodeRunningPreview
                      ? undefined
                      : '点击管理该节点环境'
                  }
                  className={`relative w-full flex flex-col justify-start items-stretch gap-1.5 text-left rounded-xl border p-3 cursor-pointer transition-all ${dropCardClass}`}
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="min-w-0 flex items-center gap-1.5">
                      <span className="inline-flex items-center justify-center gap-1 h-5 px-1.5 rounded bg-slate-200 dark:bg-slate-800 text-slate-700 dark:text-slate-300 text-[10px] leading-none font-mono uppercase shrink-0">
                        {node.provider.toLowerCase() === 'local' ? (
                          <Monitor className="w-2.5 h-2.5 shrink-0" />
                        ) : node.provider.toLowerCase() === 'ssh' ? (
                          <Server className="w-2.5 h-2.5 shrink-0" />
                        ) : (
                          <Cloud className="w-2.5 h-2.5 shrink-0" />
                        )}
                        <span>{node.provider}</span>
                      </span>
                      <span className="font-semibold text-xs leading-5 truncate">{node.name}</span>
                    </div>
                    <div className="flex items-center gap-1 shrink-0">
                      {node.online && node.overview_ready && node.jasna_installed && !isDeploying && (
                        isRunningRepair ? (
                          <span className="inline-flex items-center justify-center gap-1 h-5 px-2 rounded-full border border-emerald-500/35 bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 text-[10px] leading-none font-sans font-medium whitespace-nowrap shrink-0">
                            <span className="w-1.5 h-1.5 rounded-full bg-emerald-500 animate-pulse shrink-0" />
                            {runningLabel}
                          </span>
                        ) : !isFullLoad ? (
                          <span className="inline-flex items-center justify-center h-5 px-2 rounded-full border border-slate-300/80 dark:border-slate-700 bg-slate-100 dark:bg-slate-800/80 text-slate-500 dark:text-slate-400 text-[10px] leading-none font-sans whitespace-nowrap shrink-0">
                            空闲
                          </span>
                        ) : null
                      )}
                      <span className="relative inline-flex group/badge shrink-0" title={badgeTooltip}>
                        <span
                          className={`inline-flex items-center justify-center h-5 px-2 rounded-full border text-[10px] leading-none whitespace-nowrap shrink-0 ${badge.cls}`}
                        >
                          {badge.label}
                        </span>
                        {badgeTooltip && (
                          <span className="pointer-events-none opacity-0 group-hover/badge:opacity-100 transition-opacity duration-150 absolute right-0 bottom-full mb-1.5 z-30 w-max max-w-[260px] whitespace-normal rounded-lg border border-slate-200 dark:border-slate-700 bg-white dark:bg-slate-900 px-2.5 py-1.5 text-[11px] leading-snug text-slate-700 dark:text-slate-200 shadow-lg">
                            {badgeTooltip}
                          </span>
                        )}
                      </span>
                    </div>
                  </div>
                  <div className="flex items-center justify-between gap-2 text-[11px] font-mono text-slate-400">
                    <span className="truncate" title={gpuText || undefined}>
                      {gpuText || '待探测 GPU'}
                    </span>
                    <div className="flex items-center gap-2 shrink-0">
                      {(() => {
                        const nodeReclaim =
                          !node.provider || node.provider === 'colab'
                            ? getColabReclaimStats(node.node_key)
                            : null;
                        if (!nodeReclaim) return null;
                        const textCls =
                          nodeReclaim.inFinalCountdown || nodeReclaim.level === 'critical'
                            ? 'text-rose-400'
                            : nodeReclaim.level === 'warning'
                            ? 'text-amber-400'
                            : 'text-slate-400';
                        return (
                          <span
                            className={`inline-flex items-center gap-1 font-mono tabular-nums ${textCls}`}
                            title={`剩余 ${nodeReclaim.remainingText} · 预计 ${nodeReclaim.expiresAtText} 回收（上限 ${formatRuntimeHours(nodeReclaim.maxRuntimeHours)}h）`}
                          >
                            <Trash2 className="w-3 h-3 shrink-0" />
                            <span>{nodeReclaim.remainingCompactText}</span>
                          </span>
                        );
                      })()}
                      <span
                        className={`inline-flex items-center gap-1 shrink-0 tabular-nums ${isDiskLow ? 'text-amber-400' : ''}`}
                        title={diskTooltip}
                      >
                        <HardDrive className="w-3 h-3 shrink-0" />
                        <span>{diskTotalLabel}</span>
                      </span>
                    </div>
                  </div>
                  {node.online && gpuList.length > 0 && (
                    <div className="grid grid-cols-2 gap-2 pt-0.5">
                      <div className="space-y-0.5">
                        <div className="flex justify-between text-[10px] font-mono">
                          <span className="text-slate-500">负载</span>
                          <span className="text-emerald-400">{gpuUtilPct}%</span>
                        </div>
                        <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                          <div
                            className="h-full rounded-full bg-emerald-500 transition-all duration-300"
                            style={{ width: `${gpuUtilPct}%` }}
                          />
                        </div>
                      </div>
                      <div className="space-y-0.5">
                        <div className="flex justify-between text-[10px] font-mono">
                          <span className="text-slate-500">显存</span>
                          <span className="text-indigo-400 truncate">
                            {gpuMemUsedGB.toFixed(1)}/{Math.round(gpuMemTotalGB)}G
                          </span>
                        </div>
                        <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                          <div
                            className="h-full rounded-full bg-indigo-500 transition-all duration-300"
                            style={{ width: `${gpuMemPct}%` }}
                          />
                        </div>
                      </div>
                    </div>
                  )}
                  {(showUploadTargets || fallbackStorageDisk) && (
                    <div className="space-y-1.5 pt-0.5">
                      {showUploadTargets ? (
                        storageTargets.map((st) => {
                          const iconCls =
                            st.kind === 'drive_mount'
                              ? 'text-sky-400'
                              : st.kind === 'local_dir'
                              ? 'text-violet-400'
                              : 'text-emerald-400';
                          const valCls = st.isCritical
                            ? 'text-rose-400'
                            : st.isLow
                            ? 'text-amber-400'
                            : st.kind === 'drive_mount'
                            ? 'text-sky-400'
                            : st.kind === 'local_dir'
                            ? 'text-violet-400'
                            : 'text-emerald-400';
                          const barCls = st.isCritical
                            ? 'bg-rose-500'
                            : st.isLow
                            ? 'bg-amber-500'
                            : st.kind === 'drive_mount'
                            ? 'bg-sky-500'
                            : st.kind === 'local_dir'
                            ? 'bg-violet-500'
                            : 'bg-emerald-500';
                          return (
                            <div key={st.key} className="space-y-0.5" title={st.tooltipText}>
                              <div className="flex items-center justify-between gap-2 text-[10px] font-mono">
                                <span className="inline-flex items-center gap-1 min-w-0 text-slate-500">
                                  {st.isCloud ? (
                                    <Cloud className={`w-3 h-3 shrink-0 ${iconCls}`} />
                                  ) : (
                                    <HardDrive className={`w-3 h-3 shrink-0 ${iconCls}`} />
                                  )}
                                  <span className="truncate text-slate-400">{st.displayTarget}</span>
                                  <span className="px-1 rounded bg-emerald-500/15 text-emerald-500 dark:text-emerald-400 font-sans text-[9px] shrink-0">
                                    {st.badgeLabel}
                                  </span>
                                </span>
                                <span className={`tabular-nums shrink-0 ${valCls}`}>
                                  {st.valueText}
                                </span>
                              </div>
                              <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                                <div
                                  className={`h-full rounded-full transition-all duration-300 ${barCls}`}
                                  style={{ width: `${st.pct}%` }}
                                />
                              </div>
                            </div>
                          );
                        })
                      ) : fallbackStorageDisk ? (
                        <div className="space-y-0.5" title={fallbackStorageDisk.tooltipText}>
                          <div className="flex items-center justify-between gap-2 text-[10px] font-mono">
                            <span className="inline-flex items-center gap-1 min-w-0 text-slate-500">
                              <HardDrive className="w-3 h-3 shrink-0 text-cyan-400" />
                              <span className="truncate text-slate-400">
                                {fallbackStorageDisk.displayTarget}
                              </span>
                              <span className="px-1 rounded bg-cyan-500/15 text-cyan-600 dark:text-cyan-400 font-sans text-[9px] shrink-0">
                                存储盘
                              </span>
                            </span>
                            <span
                              className={`tabular-nums shrink-0 ${
                                fallbackStorageDisk.isCritical
                                  ? 'text-rose-400'
                                  : fallbackStorageDisk.isLow
                                  ? 'text-amber-400'
                                  : 'text-cyan-400'
                              }`}
                            >
                              {fallbackStorageDisk.valueText}
                            </span>
                          </div>
                          <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                            <div
                              className={`h-full rounded-full transition-all duration-300 ${
                                fallbackStorageDisk.isCritical
                                  ? 'bg-rose-500'
                                  : fallbackStorageDisk.isLow
                                  ? 'bg-amber-500'
                                  : 'bg-cyan-500'
                              }`}
                              style={{ width: `${fallbackStorageDisk.pct}%` }}
                            />
                          </div>
                        </div>
                      ) : null}
                    </div>
                  )}
                  {isDeploying ? (
                    <div className="space-y-1 pt-0.5">
                      <div className="flex items-center justify-between gap-2 text-[10px]">
                        <span className="text-sky-400 truncate">
                          {node.deploy_step ||
                            (node.deploy_stage === 'queued' ? '正在后台下发部署' : '正在部署 Jasna')}
                        </span>
                        <div className="flex items-center gap-1.5 shrink-0">
                          <span className="font-mono text-sky-300">
                            {deployPct > 0
                              ? `${deployPct}%`
                              : node.deploy_stage === 'queued'
                              ? '下发中'
                              : '进行中'}
                          </span>
                          {onCancelNodeDeploy && (
                            <button
                              type="button"
                              disabled={cancellingDeployNodeKey === node.node_key}
                              onClick={(e) => {
                                e.stopPropagation();
                                void onCancelNodeDeploy(node.node_key);
                              }}
                              title="终止卡住或进行中的部署，释放节点状态以便恢复或重新部署"
                              className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-rose-500/20 hover:bg-rose-500/30 text-rose-400 border border-rose-500/35 text-[10px] font-medium cursor-pointer disabled:opacity-50"
                            >
                              {cancellingDeployNodeKey === node.node_key ? (
                                <Loader2 className="w-2.5 h-2.5 animate-spin" />
                              ) : (
                                <Square className="w-2.5 h-2.5" />
                              )}
                              停止
                            </button>
                          )}
                        </div>
                      </div>
                      <div className="w-full h-1.5 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                        <div
                          className="h-full rounded-full bg-sky-500 transition-all duration-300"
                          style={{ width: `${Math.max(deployPct, 8)}%` }}
                        />
                      </div>
                      {node.deploy_needs_confirm && (
                        <div className="text-[10px] text-amber-400 truncate">
                          等待确认（点击进入节点处理）
                        </div>
                      )}
                    </div>
                  ) : deployFailed ? (
                    <div
                      className="text-[10px] text-rose-400 truncate"
                      title={node.deploy_error || node.deploy_step || '部署失败'}
                    >
                      部署失败: {node.deploy_error || node.deploy_step || '点击进入查看日志'}
                    </div>
                  ) : showExtraReason ? (
                    <div className="text-[10px] text-amber-400/90 truncate">
                      {node.ineligible_reasons![0]}
                    </div>
                  ) : null}
                  {(node.activated_key_names && node.activated_key_names.length > 0) ||
                  node.key_blocked_reason ? (
                    <div className="flex flex-wrap items-center gap-1 pt-0.5">
                      {node.activated_key_names?.map((kName) => (
                        <span
                          key={kName}
                          className="inline-flex items-center px-1.5 py-0.2 rounded bg-amber-500/10 border border-amber-500/25 text-amber-600 dark:text-amber-300 text-[10px] font-mono truncate max-w-[140px]"
                        >
                          Key: {kName}
                        </span>
                      ))}
                      {node.key_blocked_reason && (
                        <span className="inline-flex items-center px-1.5 py-0.2 rounded bg-rose-500/10 border border-rose-500/25 text-rose-500 dark:text-rose-400 text-[10px] truncate">
                          {node.key_blocked_reason}
                        </span>
                      )}
                    </div>
                  ) : null}
                  {onToggleNodeDispatch && (
                    <div
                      className="flex items-center justify-between gap-2 pt-1.5 mt-auto border-t border-slate-200/60 dark:border-slate-800/70"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <span
                        className={`text-[10px] truncate ${
                          isManuallyDisabled
                            ? 'text-rose-500 dark:text-rose-400 font-medium'
                            : 'text-slate-500'
                        }`}
                      >
                        {isManuallyDisabled ? '已停止接收新任务' : '允许接收任务下发'}
                      </span>
                      <button
                        type="button"
                        disabled={isTogglingNode}
                        onClick={(e) => {
                          e.stopPropagation();
                          void onToggleNodeDispatch(node.node_key, !isManuallyDisabled);
                        }}
                        className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-md border text-[10px] font-medium shrink-0 cursor-pointer disabled:opacity-50 ${
                          isManuallyDisabled
                            ? 'border-emerald-500/35 bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 hover:bg-emerald-500/25'
                            : 'border-rose-500/30 bg-rose-500/10 text-rose-600 dark:text-rose-400 hover:bg-rose-500/20'
                        }`}
                      >
                        {isTogglingNode ? (
                          <Loader2 className="w-2.5 h-2.5 animate-spin" />
                        ) : isManuallyDisabled ? (
                          <Play className="w-2.5 h-2.5 fill-current" />
                        ) : (
                          <Pause className="w-2.5 h-2.5" />
                        )}
                        <span>{isManuallyDisabled ? '启用' : '停用'}</span>
                      </button>
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* Running Across Nodes */}
      <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="text-xs font-semibold text-slate-700 dark:text-slate-300 flex flex-wrap items-center gap-1.5">
            <Play className="w-3.5 h-3.5 text-emerald-400 fill-current" />
            <span>运行中的任务 ({runningTasks.length})</span>
            {hasNodeHoverLink && activeHoveredNode && (
              <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full border border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 text-[10px] font-medium">
                节点 {activeHoveredNode.name} · {hoveredNodeTasks.length} 个关联任务
              </span>
            )}
          </div>
          {runningTasks.length > 0 && (
            <span className="text-[11px] text-slate-500">
              悬停任务可高亮对应节点，悬停节点可预览关联任务
            </span>
          )}
        </div>

        {runningTasks.length === 0 ? (
          <div className="text-xs text-slate-500 py-2">当前无正在运行的任务</div>
        ) : (
          <div className="grid gap-2.5 [grid-template-columns:repeat(auto-fill,minmax(min(100%,380px),1fr))]">
            {runningTasks.map((mt) => {
              const adapted = managedTaskToJasnaStatus(mt);
              const colabReclaim = getColabReclaimStats(mt.assigned_node);
              const isSelfHovered = activeHoveredTask?.id === mt.id;
              const isLinkedByNodeHover = hasNodeHoverLink && hoveredNodeTaskIdSet.has(mt.id);
              const isDimmedByNodeHover = hasNodeHoverLink && !isLinkedByNodeHover;
              const isTaskHighlighted = isLinkedByNodeHover || (isSelfHovered && hasTaskHoverLink);
              const taskCardClass = isTaskHighlighted
                ? 'border-emerald-500/70 dark:border-emerald-400/70 ring-1 ring-emerald-500/35 dark:ring-emerald-400/35 bg-emerald-500/[0.05] dark:bg-emerald-500/[0.07]'
                : isDimmedByNodeHover
                ? 'border-emerald-500/20 bg-slate-50/70 dark:bg-slate-950/60 opacity-70'
                : 'border-emerald-500/30 bg-slate-50/70 dark:bg-slate-950/60 hover:border-emerald-500/50';
              const nodeBadgeClass = isTaskHighlighted
                ? 'bg-emerald-500/20 text-emerald-700 dark:text-emerald-300 border-emerald-500/45'
                : 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 border-emerald-500/30';
              return (
                <div
                  key={mt.id}
                  onMouseEnter={() => {
                    if (!draggedTask) setHoveredTaskId(mt.id);
                  }}
                  onMouseLeave={() =>
                    setHoveredTaskId((prev) => (prev === mt.id ? null : prev))
                  }
                  onClick={() => onSelectTask(mt)}
                  className={`rounded-xl border p-3 flex flex-col justify-start gap-2 cursor-pointer transition-all duration-150 ${taskCardClass}`}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0 flex-1 space-y-1">
                      <div className="flex items-center gap-1.5 min-w-0">
                        <span
                          className={`inline-flex items-center justify-center gap-1 h-[22px] px-1.5 rounded border text-[10px] leading-normal font-mono whitespace-nowrap shrink-0 transition-colors ${nodeBadgeClass}`}
                        >
                          {mt.assigned_node && <Server className="w-3 h-3 shrink-0" />}
                          <span>{mt.assigned_node_name || mt.assigned_node || '派发中'}</span>
                        </span>
                        <span className="font-semibold text-xs leading-5 truncate" title={mt.title}>
                          {mt.title}
                        </span>
                      </div>
                      <div className="flex flex-wrap items-center gap-1">
                        <span
                          className={`inline-flex items-center justify-center h-[22px] px-1.5 rounded border text-[10px] leading-normal whitespace-nowrap ${
                            mt.spec.mode === 'trial'
                              ? 'border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400'
                              : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
                          }`}
                        >
                          {mt.spec.mode === 'trial' ? '试用测速' : '正式修复'}
                        </span>
                        <span className="inline-flex items-center justify-center h-[22px] px-1.5 rounded border border-indigo-500/30 bg-indigo-500/10 text-indigo-600 dark:text-indigo-300 text-[10px] leading-normal whitespace-nowrap">
                          {formatCompactModelLabel(mt.spec.model, mt.spec.model_label)}
                        </span>
                        {mt.assigned_gpu && (
                          <span className="inline-flex items-center justify-center h-5 px-1.5 rounded bg-violet-500/15 text-violet-600 dark:text-violet-400 border border-violet-500/30 text-[10px] leading-none font-mono whitespace-nowrap">
                            GPU #{mt.assigned_gpu}
                          </span>
                        )}
                        {mt.assigned_key_name && (
                          <span className="inline-flex items-center justify-center h-5 px-1.5 rounded bg-amber-500/15 text-amber-600 dark:text-amber-300 border border-amber-500/30 text-[10px] leading-none font-mono whitespace-nowrap">
                            Key: {mt.assigned_key_name}
                          </span>
                        )}
                        {mt.external && (
                          <span className="inline-flex items-center justify-center h-5 px-1.5 rounded bg-amber-500/15 text-amber-600 dark:text-amber-400 border border-amber-500/30 text-[10px] leading-none whitespace-nowrap">
                            节点独立
                          </span>
                        )}
                        {colabReclaim && renderReclaimBadge(colabReclaim, false)}
                      </div>
                    </div>
                    <div
                      className="flex items-center gap-1 shrink-0"
                      onClick={(e) => e.stopPropagation()}
                    >
                      {mt.remote_task_id && (
                        <CardActionButton
                          tone="sky"
                          iconOnly
                          onClick={() => onOpenLogs(mt.id)}
                          title="查看日志"
                          aria-label="查看日志"
                          icon={<FileText className="w-3.5 h-3.5 shrink-0" />}
                        />
                      )}
                      {(!mt.external || Boolean(mt.remote_task_id)) && (
                        <CardActionButton
                          tone="rose"
                          iconOnly
                          disabled={busyTaskId === mt.id}
                          onClick={() => onCancelTask(mt)}
                          title="停止任务"
                          aria-label="停止任务"
                          icon={<Square className="w-3 h-3 fill-current shrink-0" />}
                        />
                      )}
                    </div>
                  </div>

                  <TaskStageProgress
                    task={adapted}
                    compact
                    colabRemainingSec={colabReclaim ? colabReclaim.remainingMs / 1000 : undefined}
                    colabRemainingText={colabReclaim?.remainingText}
                  />

                  {mt.needs_confirm && (
                    <div
                      className="rounded-lg border border-amber-500/40 bg-amber-500/10 px-2.5 py-1.5 flex items-center justify-between gap-2 text-[11px]"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <span className="text-amber-600 dark:text-amber-300 truncate" title={mt.confirm_prompt}>
                        等待确认：{mt.confirm_prompt}
                      </span>
                      <button
                        type="button"
                        onClick={() => onConfirmTask(mt.id, 'y')}
                        className="inline-flex items-center justify-center h-5 px-2 rounded-md bg-amber-500 text-slate-950 font-semibold text-[11px] leading-none shrink-0 cursor-pointer"
                      >
                        发送 y
                      </button>
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* Local Pending / Paused Queue */}
      <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="text-xs font-semibold text-slate-700 dark:text-slate-300 flex items-center gap-1.5">
            <Clock className="w-3.5 h-3.5 text-amber-400" />
            本地待调度队列 ({displayedQueuedTasks.length})
          </div>
          {displayedQueuedTasks.length > 0 && (
            <span className="text-[11px] text-slate-500">
              {displayedQueuedTasks.length > 1
                ? '按住拉手或卡片拖拽调整顺序，或直接拖到上方就绪节点分配（Esc 取消）'
                : '按住拉手或卡片直接拖到上方就绪节点即可分配（Esc 取消）'}
            </span>
          )}
        </div>

        {displayedQueuedTasks.length === 0 ? (
          <div className="text-xs text-slate-500 py-2">
            待调度队列为空，点击右上角「发布任务」即可向多节点任务池投递任务
          </div>
        ) : (
          <div className="grid gap-2.5 [grid-template-columns:repeat(auto-fill,minmax(min(100%,380px),1fr))]">
            {displayedQueuedTasks.map((mt, idx) => {
              const isDragging = dragTaskId === mt.id;
              const canDrag = canDragQueuedTask(mt);
              return (
                <div
                  key={mt.id}
                  ref={(el) => {
                    queuedCardRefs.current[mt.id] = el;
                  }}
                  onPointerDown={(e) => startQueuedPointerDrag(e, mt.id, false)}
                  onClick={() => {
                    if (suppressCardClickRef.current) return;
                    onSelectTask(mt);
                  }}
                  className={`rounded-xl border p-3 flex flex-col justify-between gap-2 cursor-pointer transition-colors ${
                    canDrag ? 'select-none' : ''
                  } ${
                    isDragging
                      ? 'border-dashed border-amber-400/80 bg-amber-500/10 opacity-45'
                      : 'border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 hover:border-amber-500/40'
                  }`}
                >
                  {renderQueuedCardContent(mt, idx, false)}
                </div>
              );
            })}
          </div>
        )}

        {dragTaskId && dragPointerPos && dragBoxSize && (() => {
          const overlayIdx = displayedQueuedTasks.findIndex((t) => t.id === dragTaskId);
          const overlayTask = overlayIdx >= 0 ? displayedQueuedTasks[overlayIdx] : null;
          if (!overlayTask) return null;
          const hoveredNode = dragHoverNodeKey
            ? sortedNodes.find((n) => n.node_key === dragHoverNodeKey) ?? null
            : null;
          const hoveredDrop = hoveredNode ? getNodeDropEligibility(hoveredNode, overlayTask) : null;
          const overlayBorderCls = hoveredNode
            ? hoveredDrop?.eligible
              ? 'border-emerald-400 ring-2 ring-emerald-400/75'
              : 'border-rose-400 ring-2 ring-rose-400/60'
            : 'border-amber-400 ring-2 ring-amber-400/60';
          return (
            <div
              className={`fixed pointer-events-none z-50 rounded-xl border bg-white/95 dark:bg-slate-900/95 p-3 flex flex-col justify-between gap-2 shadow-2xl scale-[1.02] ${overlayBorderCls}`}
              style={{
                left: dragPointerPos.x - dragBoxSize.offsetX,
                top: dragPointerPos.y - dragBoxSize.offsetY,
                width: dragBoxSize.width,
              }}
            >
              {hoveredNode && hoveredDrop && (
                <div
                  className={`inline-flex items-center gap-1.5 rounded-lg px-2 py-1 text-[11px] font-semibold ${
                    hoveredDrop.eligible
                      ? 'bg-emerald-500/20 text-emerald-400 border border-emerald-500/40'
                      : 'bg-rose-500/20 text-rose-400 border border-rose-500/40'
                  }`}
                >
                  {hoveredDrop.alreadyAssigned ? (
                    <>
                      <CheckCircle2 className="w-3 h-3 shrink-0" />
                      <span className="truncate">当前已分配至 {hoveredNode.name}</span>
                    </>
                  ) : hoveredDrop.eligible ? (
                    <>
                      <Send className="w-3 h-3 shrink-0" />
                      <span className="truncate">松手指定节点：{hoveredNode.name}</span>
                    </>
                  ) : (
                    <>
                      <AlertTriangle className="w-3 h-3 shrink-0" />
                      <span className="truncate">
                        不可分配至 {hoveredNode.name}：{hoveredDrop.reason || '节点未就绪'}
                      </span>
                    </>
                  )}
                </div>
              )}
              {renderQueuedCardContent(overlayTask, overlayIdx, true)}
            </div>
          );
        })()}
      </div>

      {/* Persistent Local History */}
      <div className="rounded-2xl border border-slate-200 dark:border-slate-800 bg-white dark:bg-slate-900 p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="text-xs font-semibold text-slate-700 dark:text-slate-300 flex items-center gap-1.5">
            <CheckCircle2 className="w-3.5 h-3.5 text-emerald-600 dark:text-emerald-400" />
            本地持久化任务历史 ({historyTasks.length})
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {(['all', 'succeeded', 'failed', 'cancelled'] as HistoryFilter[]).map((f) => (
              <button
                key={f}
                type="button"
                onClick={() => setHistoryFilter(f)}
                className={`inline-flex items-center justify-center h-6 px-2.5 rounded-lg text-[11px] leading-none cursor-pointer border ${
                  historyFilter === f
                    ? 'border-emerald-500/40 bg-emerald-500/15 text-emerald-700 dark:text-emerald-400 font-semibold'
                    : 'border-slate-300 dark:border-slate-700 text-slate-600 dark:text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800'
                }`}
              >
                {f === 'all'
                  ? '全部'
                  : f === 'succeeded'
                  ? '已完成'
                  : f === 'failed'
                  ? '失败'
                  : '已取消'}
              </button>
            ))}
            {historyNodes.length > 0 && (
              <select
                value={historyNodeFilter}
                onChange={(e) => setHistoryNodeFilter(e.target.value)}
                className="rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-2 py-1 text-[11px] text-slate-700 dark:text-slate-300 focus:outline-none"
              >
                <option value="all">全部节点</option>
                {historyNodes.map(([key, name]) => (
                  <option key={key} value={key}>
                    {name}
                  </option>
                ))}
              </select>
            )}
          </div>
        </div>

        {historyTasks.length === 0 ? (
          <div className="text-xs text-slate-500 py-2">暂无匹配的历史任务记录</div>
        ) : (
          <div className="grid gap-2.5 [grid-template-columns:repeat(auto-fill,minmax(min(100%,380px),1fr))]">
            {historyTasks.map((mt) => {
              const readyList = readyNodesForMode(mt.spec.mode);
              const targetNode = dispatchPickerByTask[mt.id] ?? '';
              const effUploadMode = (mt.effective_upload_mode || mt.spec.upload_mode || '').trim().toLowerCase();
              const isFormalRun = mt.spec.mode === 'run';
              const uploadPath = (mt.remote_path || '').trim();
              const outputPath = (mt.output_path || '').trim();
              const isLocalOnly =
                isFormalRun &&
                !uploadPath &&
                (mt.state === 'succeeded' || !mt.spec.auto_upload || effUploadMode === 'none');
              const detailLine = mt.error || uploadPath || outputPath || '';
              return (
                <div
                  key={mt.id}
                  onClick={() => onSelectTask(mt)}
                  className="rounded-xl border border-slate-200 dark:border-slate-800 bg-slate-50/70 dark:bg-slate-950/60 hover:border-slate-400 dark:hover:border-slate-600 p-3 flex flex-col justify-between gap-2 cursor-pointer transition-colors"
                >
                  <div className="space-y-1.5 min-w-0">
                    <div className="flex items-center justify-between gap-2">
                      <div className="min-w-0 flex items-center gap-1.5">
                        <span
                          className={`inline-flex items-center justify-center h-5 px-1.5 rounded border text-[10px] leading-none font-medium whitespace-nowrap shrink-0 ${
                            mt.state === 'succeeded'
                              ? 'border-emerald-500/30 bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                              : mt.state === 'failed'
                              ? 'border-rose-500/30 bg-rose-500/15 text-rose-600 dark:text-rose-400'
                              : 'border-slate-300 dark:border-slate-600/40 bg-slate-200 dark:bg-slate-800 text-slate-700 dark:text-slate-300'
                          }`}
                        >
                          {mt.state === 'succeeded'
                            ? '已完成'
                            : mt.state === 'failed'
                            ? '失败'
                            : '已取消'}
                        </span>
                        <span className="font-semibold text-xs leading-5 truncate" title={mt.title}>
                          {mt.title}
                        </span>
                      </div>
                      <span className="text-[10px] font-mono text-slate-400 shrink-0">
                        {mt.state === 'succeeded' ? '100%' : formatPctValue(mt.progress)} ·{' '}
                        {formatTaskDuration(mt.duration_sec)}
                      </span>
                    </div>

                    <div className="flex flex-wrap items-center gap-1.5 text-[10px]">
                      {mt.assigned_node && (
                        <span className="inline-flex items-center justify-center h-5 px-1.5 rounded bg-slate-200 dark:bg-slate-800 text-slate-700 dark:text-slate-300 text-[10px] leading-none font-mono whitespace-nowrap">
                          {mt.assigned_node_name || mt.assigned_node}
                        </span>
                      )}
                      <span
                        className={`inline-flex items-center justify-center h-5 px-1.5 rounded border text-[10px] leading-none whitespace-nowrap ${
                          mt.spec.mode === 'trial'
                            ? 'border-amber-500/30 bg-amber-500/10 text-amber-600 dark:text-amber-400'
                            : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
                        }`}
                      >
                        {mt.spec.mode === 'trial' ? '试用测速' : '正式修复'}
                      </span>
                      <span className="inline-flex items-center justify-center h-5 px-1.5 rounded border border-indigo-500/30 bg-indigo-500/10 text-indigo-600 dark:text-indigo-300 text-[10px] leading-none whitespace-nowrap">
                        {formatCompactModelLabel(mt.spec.model, mt.spec.model_label)}
                      </span>
                      {isLocalOnly && (
                        <span className="inline-flex items-center justify-center h-5 px-1.5 rounded border border-rose-500/35 bg-rose-500/12 text-rose-600 dark:text-rose-400 text-[10px] leading-none font-semibold whitespace-nowrap">
                          仅保留本地
                        </span>
                      )}
                      {mt.external && (
                        <span className="inline-flex items-center justify-center h-5 px-1.5 rounded bg-amber-500/15 text-amber-600 dark:text-amber-400 border border-amber-500/30 text-[10px] leading-none whitespace-nowrap">
                          节点独立
                        </span>
                      )}
                    </div>

                    <div className="flex items-end justify-between gap-2 text-[11px] min-w-0">
                      <div className="font-mono min-w-0 flex-1 space-y-0.5" title={detailLine}>
                        {mt.error ? (
                          <div className="truncate text-rose-500 dark:text-rose-400">{mt.error}</div>
                        ) : isFormalRun ? (
                          uploadPath ? (
                            <div className="truncate">
                              <span className="text-slate-500 font-sans">上传目录: </span>
                              <span className="text-indigo-500 dark:text-indigo-400">{uploadPath}</span>
                            </div>
                          ) : outputPath ? (
                            <div className="truncate text-slate-400">
                              <span className="text-slate-500 font-sans">输出路径: </span>
                              {outputPath}
                            </div>
                          ) : isLocalOnly ? (
                            <div className="truncate">
                              <span className="text-slate-500 font-sans">上传目录: </span>
                              <span className="text-rose-600 dark:text-rose-400 font-semibold font-sans">
                                仅保留本地（未上传云端）
                              </span>
                            </div>
                          ) : null
                        ) : (
                          <div className="truncate text-slate-400">
                            {outputPath || '试用测速（不生成成品）'}
                          </div>
                        )}
                      </div>
                      <div className="flex items-center gap-2 shrink-0 text-[10px]">
                        {(mt.attempts?.length ?? 0) > 1 && (
                          <span className="text-amber-500 dark:text-amber-400 whitespace-nowrap">
                            {mt.attempts?.length} 次尝试
                          </span>
                        )}
                        <span className="font-mono text-slate-500 whitespace-nowrap">
                          {formatTaskTime(mt.finished_at || mt.updated_at)}
                        </span>
                      </div>
                    </div>
                  </div>

                  <div
                    className="flex items-center justify-between gap-1.5 pt-2 border-t border-slate-200/70 dark:border-slate-800/80"
                    onClick={(e) => e.stopPropagation()}
                  >
                    {!mt.external && !isNodeLocalManagedTask(mt) && readyList.length > 0 ? (
                      <div className="inline-flex items-center gap-1 rounded-lg border border-slate-300 dark:border-slate-700 bg-white dark:bg-slate-900 px-1.5 py-0.5 min-w-0">
                        <select
                          value={targetNode}
                          onChange={(e) =>
                            setDispatchPickerByTask((prev) => ({
                              ...prev,
                              [mt.id]: e.target.value,
                            }))
                          }
                          className="bg-white dark:bg-slate-900 text-[10px] text-slate-700 dark:text-slate-200 focus:outline-none max-w-[88px] truncate rounded px-0.5"
                        >
                          <option value="">换节点...</option>
                          {readyList.map((n) => (
                            <option key={n.node_key} value={n.node_key}>
                              {n.name}
                            </option>
                          ))}
                        </select>
                        <button
                          type="button"
                          disabled={!targetNode || busyTaskId === mt.id}
                          onClick={() => onRetryTask(mt, 'redispatch', targetNode)}
                          className="inline-flex items-center justify-center h-5 px-1.5 rounded bg-sky-500/20 text-sky-600 dark:text-sky-400 hover:bg-sky-500/30 disabled:opacity-40 text-[10px] leading-none cursor-pointer shrink-0"
                        >
                          重跑
                        </button>
                      </div>
                    ) : (
                      <div />
                    )}

                    <div className="flex items-center gap-1 shrink-0">
                      {(mt.resumable ||
                        ((mt.state === 'failed' || mt.state === 'cancelled') &&
                          !!mt.assigned_node &&
                          !!mt.remote_task_id)) && (
                        <CardActionButton
                          tone="amber"
                          iconOnly
                          disabled={busyTaskId === mt.id}
                          onClick={() => onRetryTask(mt, 'resume_in_place')}
                          title="原节点续传"
                          aria-label="原节点续传"
                          icon={<RotateCcw className="w-3 h-3 shrink-0" />}
                        />
                      )}
                      {!mt.external && (
                        <CardActionButton
                          tone="emerald"
                          iconOnly
                          disabled={busyTaskId === mt.id}
                          onClick={() => onRetryTask(mt, 'redispatch')}
                          title={isNodeLocalManagedTask(mt) ? '原节点重跑' : '自动重派'}
                          aria-label={isNodeLocalManagedTask(mt) ? '原节点重跑' : '自动重派'}
                          icon={<Send className="w-3 h-3 shrink-0" />}
                        />
                      )}
                      <CardActionButton
                        tone="neutral"
                        iconOnly
                        onClick={() => onCloneTask(mt)}
                        title="复用配置"
                        aria-label="复用配置"
                        icon={<Copy className="w-3 h-3 shrink-0" />}
                      />
                      {mt.remote_task_id && (
                        <CardActionButton
                          tone="sky"
                          iconOnly
                          onClick={() => onOpenLogs(mt.id)}
                          title="查看日志"
                          aria-label="查看日志"
                          icon={<FileText className="w-3 h-3 shrink-0" />}
                        />
                      )}
                      <CardActionButton
                        tone="rose"
                        iconOnly
                        disabled={busyTaskId === mt.id}
                        onClick={() => onDeleteTask(mt)}
                        title="删除记录"
                        aria-label="删除记录"
                        icon={<Trash2 className="w-3 h-3 shrink-0" />}
                      />
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {hasNodeHoverLink && activeHoveredNode && typeof document !== 'undefined' &&
        createPortal(
          <div
            ref={nodeHoverPopoverRef}
            style={{
              position: 'fixed',
              top: `${nodeHoverPopoverPos.top}px`,
              left: `${nodeHoverPopoverPos.left}px`,
              visibility: nodeHoverPopoverPos.positioned ? 'visible' : 'hidden',
            }}
            className="pointer-events-none z-[65] w-80 max-w-[calc(100vw-16px)] rounded-xl border border-emerald-500/35 bg-white/95 dark:bg-slate-900/95 backdrop-blur-md shadow-lg p-3 space-y-2 text-xs text-slate-800 dark:text-slate-100"
          >
            <div className="flex items-center justify-between gap-2 pb-1.5 border-b border-slate-200 dark:border-slate-800">
              <div className="flex items-center gap-1.5 min-w-0 font-semibold">
                <Server className="w-3.5 h-3.5 text-emerald-600 dark:text-emerald-400 shrink-0" />
                <span className="truncate">{activeHoveredNode.name}</span>
              </div>
              <span className="shrink-0 text-[10px] px-1.5 py-0.5 rounded-full bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 border border-emerald-500/30 font-medium">
                {hoveredNodeTasks.length} 个运行中任务
              </span>
            </div>

            <div className="space-y-2">
              {hoveredNodeTasks.slice(0, 4).map((mt) => {
                const adapted = managedTaskToJasnaStatus(mt);
                const stageMeta = getTaskStageMeta(adapted, true);
                const pct = Math.max(0, Math.min(100, mt.progress || 0));
                return (
                  <div key={mt.id} className="space-y-1">
                    <div className="flex items-center justify-between gap-2">
                      <span className="font-medium truncate text-[11px]">{mt.title}</span>
                      <span className="shrink-0 font-mono text-[10px] text-emerald-600 dark:text-emerald-400">
                        {formatPctValue(pct)}
                      </span>
                    </div>
                    <div className="flex items-center justify-between gap-1.5 text-[10px]">
                      <div className="flex items-center gap-1 min-w-0">
                        <span className={`px-1.5 py-0.5 rounded border leading-none ${stageMeta.cls}`}>
                          {stageMeta.label}
                        </span>
                        {mt.assigned_gpu && (
                          <span className="px-1.5 py-0.5 rounded bg-violet-500/15 text-violet-600 dark:text-violet-300 font-mono leading-none">
                            GPU #{mt.assigned_gpu}
                          </span>
                        )}
                      </div>
                      <span className="text-[10px] text-slate-400 truncate">
                        {formatCompactModelLabel(mt.spec.model, mt.spec.model_label)}
                      </span>
                    </div>
                    <div className="h-1 rounded-full bg-slate-200 dark:bg-slate-800 overflow-hidden">
                      <div
                        className="h-full rounded-full bg-emerald-500 transition-all"
                        style={{ width: `${pct}%` }}
                      />
                    </div>
                  </div>
                );
              })}
              {hoveredNodeTasks.length > 4 && (
                <div className="text-[10px] text-slate-500 dark:text-slate-400 pt-0.5">
                  + 其余 {hoveredNodeTasks.length - 4} 个关联任务（已在下方高亮）
                </div>
              )}
            </div>
          </div>,
          document.body,
        )}
    </div>
  );
};
