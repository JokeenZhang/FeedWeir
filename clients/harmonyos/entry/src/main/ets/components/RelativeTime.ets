/**
 * Format ISO / SQLite timestamp into concise Chinese relative labels for mobile feed cards.
 */
export function formatRelativeTime(raw: string): string {
  const trimmed = (raw ?? '').trim();
  if (!trimmed) {
    return '';
  }
  const normalized = trimmed.includes('T') ? trimmed : trimmed.replace(' ', 'T');
  const parsedMs = Date.parse(normalized);
  if (Number.isNaN(parsedMs)) {
    const tIdx = trimmed.indexOf('T');
    return tIdx > 0 ? trimmed.substring(0, tIdx) : trimmed.substring(0, 10);
  }
  const diffMs = Date.now() - parsedMs;
  if (diffMs < 0) {
    return formatDateShort(new Date(parsedMs));
  }
  const diffMin = Math.floor(diffMs / 60000);
  if (diffMin < 1) {
    return '刚刚';
  }
  if (diffMin < 60) {
    return `${diffMin}分钟前`;
  }
  const diffHour = Math.floor(diffMin / 60);
  if (diffHour < 24) {
    return `${diffHour}小时前`;
  }
  const date = new Date(parsedMs);
  const now = new Date();
  const yesterdayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1).getTime();
  const todayStart = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  if (parsedMs >= yesterdayStart && parsedMs < todayStart) {
    return `昨天 ${padTwo(date.getHours())}:${padTwo(date.getMinutes())}`;
  }
  return formatDateShort(date, now.getFullYear());
}

function padTwo(n: number): string {
  return n < 10 ? `0${n}` : `${n}`;
}

function formatDateShort(d: Date, currentYear?: number): string {
  const month = padTwo(d.getMonth() + 1);
  const day = padTwo(d.getDate());
  if (currentYear !== undefined && d.getFullYear() === currentYear) {
    return `${month}-${day}`;
  }
  return `${d.getFullYear()}-${month}-${day}`;
}
