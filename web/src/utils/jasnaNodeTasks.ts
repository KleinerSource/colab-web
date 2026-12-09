import { getSessionKey } from '../components/AccountBadge';
import type { SessionInfo, TaskPoolSnapshot } from '../types';

export interface NodeRunningJasnaInfo {
  running: boolean;
  count: number;
  titles: string[];
}

export function getNodeRunningJasnaInfo(
  session: SessionInfo,
  taskPool?: TaskPoolSnapshot | null
): NodeRunningJasnaInfo {
  const sessionKey = getSessionKey(session);
  const poolTasks = (taskPool?.tasks ?? []).filter((t) => {
    if (t.state !== 'running' && t.state !== 'dispatching') return false;
    return (
      t.assigned_node === sessionKey ||
      (Boolean(session.name) && t.assigned_node === session.name)
    );
  });

  const candidateNode = (taskPool?.nodes ?? []).find(
    (n) =>
      n.node_key === sessionKey ||
      (Boolean(session.name) && n.name === session.name)
  );
  const nodeRunningCount = candidateNode
    ? Math.max(
        candidateNode.running_task_count ?? 0,
        candidateNode.active_slots ?? 0,
        candidateNode.in_flight_slots ?? 0
      )
    : 0;

  const runningText = (session.running || '').trim();
  const hasJasnaLabel = /jasna/i.test(runningText);
  let sessionRunningCount = 0;
  if (hasJasnaLabel) {
    const match = runningText.match(/(\d+)/);
    sessionRunningCount = match ? Math.max(1, Number(match[1])) : 1;
  }

  const seenTitles = new Set<string>();
  const titles: string[] = [];
  for (const t of poolTasks) {
    const title = (t.title || '').trim();
    if (title && !seenTitles.has(title)) {
      seenTitles.add(title);
      titles.push(title);
    }
  }
  if (titles.length === 0 && candidateNode?.running_task_label?.trim()) {
    titles.push(candidateNode.running_task_label.trim());
  }

  const maxCount = Math.max(poolTasks.length, nodeRunningCount, sessionRunningCount);
  const running = maxCount > 0 || hasJasnaLabel;

  return {
    running,
    count: running ? Math.max(1, maxCount) : 0,
    titles,
  };
}

export function buildJasnaStopWarningDescription(info: NodeRunningJasnaInfo): string {
  const lines: string[] = [
    `检测到当前节点仍有 ${info.count} 个 Jasna 任务正在运行中！`,
  ];

  if (info.titles.length > 0) {
    const preview = info.titles.slice(0, 3).map((t) => `• ${t}`);
    if (info.titles.length > 3) {
      preview.push(`• ... 等共 ${info.titles.length} 个任务`);
    }
    lines.push('', ...preview);
  }

  lines.push(
    '',
    '强制停止并释放 Colab 将立即中断推理、合成或上传进度，并清除容器内存与未保存数据。是否确定仍要继续释放？'
  );
  return lines.join('\n');
}
