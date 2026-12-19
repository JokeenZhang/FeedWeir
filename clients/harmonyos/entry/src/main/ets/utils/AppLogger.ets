import { fileIo as fs } from '@kit.CoreFileKit';
import { hilog } from '@kit.PerformanceAnalysisKit';
import { common } from '@kit.AbilityKit';

const DOMAIN = 0x0000;
const LOG_DIR_NAME = 'logs';
const LOG_FILE_NAME = 'feedweir.log';
const BACKUP_FILE_NAME = 'feedweir.log.1';
const MAX_LOG_BYTES = 2 * 1024 * 1024;

const SENSITIVE_KEY_PATTERN =
  '[a-z0-9_.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|apikey|cookie|authorization|sig|signature|session|username|raw_?query|feedweir_session)';

function redactUrlToHost(raw: string): string {
  const clean = raw.replace(/[.,;:}\]]+$/, '');
  const suffix = raw.substring(clean.length);
  const schemeEnd = clean.indexOf('://');
  if (schemeEnd <= 0) {
    return '[redacted-url]' + suffix;
  }
  const scheme = clean.substring(0, schemeEnd).toLowerCase();
  const rest = clean.substring(schemeEnd + 3);
  let endAuth = rest.length;
  for (let i = 0; i < rest.length; i++) {
    const ch = rest.charAt(i);
    if (ch === '/' || ch === '?' || ch === '#') {
      endAuth = i;
      break;
    }
  }
  let authority = rest.substring(0, endAuth);
  const atIdx = authority.lastIndexOf('@');
  if (atIdx >= 0) {
    authority = authority.substring(atIdx + 1);
  }
  if (!authority) {
    return '[redacted-url]' + suffix;
  }
  return `${scheme}://${authority}${suffix}`;
}

export function redactLogText(raw: string): string {
  if (!raw) {
    return '';
  }
  let out = raw;
  out = out.replace(/\b(?:https?|socks5h?|socks4a?):\/\/[^\s"'<>)]+/gi, (match: string): string => redactUrlToHost(match));
  out = out.replace(/\b(Bearer|Basic)\s+[A-Za-z0-9._~+/=-]+/gi, '$1 [REDACTED]');
  out = out.replace(/\b((?:set-)?cookie)\s*:\s*([^\r\n,"']+)/gi, '$1: [REDACTED]');
  out = out.replace(new RegExp(`"(${SENSITIVE_KEY_PATTERN})"\\s*:\\s*"([^"]*)"`, 'gi'), '"$1":"[REDACTED]"');
  out = out.replace(
    new RegExp(`\\b(${SENSITIVE_KEY_PATTERN})\\s*([=:])\\s*(?:"[^"]*"|'[^']*'|[^\\s,;"'&})]+)`, 'gi'),
    '$1$2[REDACTED]'
  );
  out = out.replace(/\bfeedweir_session=[^\s;,"')]+/gi, 'feedweir_session=[REDACTED]');
  if (out.length > 1000) {
    out = `${out.substring(0, 1000)}...(truncated)`;
  }
  return out;
}

export class AppLogger {
  private logDir: string = '';
  private logPath: string = '';
  private backupPath: string = '';

  init(context: common.Context): void {
    try {
      this.logDir = `${context.filesDir}/${LOG_DIR_NAME}`;
      this.logPath = `${this.logDir}/${LOG_FILE_NAME}`;
      this.backupPath = `${this.logDir}/${BACKUP_FILE_NAME}`;
      if (!fs.accessSync(this.logDir)) {
        fs.mkdirSync(this.logDir, true);
      }
    } catch (err) {
      hilog.warn(DOMAIN, 'FeedWeirLog', 'AppLogger init failed: %{public}s', String(err));
    }
  }

  private appendLine(level: string, tag: string, message: string): void {
    const clean = redactLogText(message);
    if (level === 'ERROR') {
      hilog.error(DOMAIN, tag, '%{public}s', clean);
    } else if (level === 'WARN') {
      hilog.warn(DOMAIN, tag, '%{public}s', clean);
    } else if (level === 'DEBUG') {
      hilog.debug(DOMAIN, tag, '%{public}s', clean);
    } else {
      hilog.info(DOMAIN, tag, '%{public}s', clean);
    }

    if (!this.logPath) {
      return;
    }
    const line = `${new Date().toISOString()} [${level}] [${tag}] ${clean}\n`;
    try {
      if (!fs.accessSync(this.logDir)) {
        fs.mkdirSync(this.logDir, true);
      }
      if (fs.accessSync(this.logPath)) {
        const stat = fs.statSync(this.logPath);
        if (stat.size > 0 && stat.size + line.length > MAX_LOG_BYTES) {
          if (fs.accessSync(this.backupPath)) {
            try {
              fs.unlinkSync(this.backupPath);
            } catch {
              // ignore backup remove failure
            }
          }
          fs.renameSync(this.logPath, this.backupPath);
        }
      }
      const file = fs.openSync(this.logPath, fs.OpenMode.CREATE | fs.OpenMode.WRITE_ONLY | fs.OpenMode.APPEND);
      try {
        fs.writeSync(file.fd, line);
      } finally {
        fs.closeSync(file);
      }
    } catch {
      // avoid recursive logging failure
    }
  }

  debug(tag: string, message: string): void {
    this.appendLine('DEBUG', tag, message);
  }

  info(tag: string, message: string): void {
    this.appendLine('INFO', tag, message);
  }

  warn(tag: string, message: string): void {
    this.appendLine('WARN', tag, message);
  }

  error(tag: string, message: string): void {
    this.appendLine('ERROR', tag, message);
  }

  getLogSizeBytes(): number {
    let total = 0;
    try {
      if (this.logPath && fs.accessSync(this.logPath)) {
        total += fs.statSync(this.logPath).size;
      }
      if (this.backupPath && fs.accessSync(this.backupPath)) {
        total += fs.statSync(this.backupPath).size;
      }
    } catch {
      return total;
    }
    return total;
  }

  readRecentLogs(maxLines: number = 400): string {
    const chunks: string[] = [];
    try {
      if (this.backupPath && fs.accessSync(this.backupPath)) {
        const oldText = fs.readTextSync(this.backupPath);
        if (oldText) {
          chunks.push(oldText);
        }
      }
      if (this.logPath && fs.accessSync(this.logPath)) {
        const curText = fs.readTextSync(this.logPath);
        if (curText) {
          chunks.push(curText);
        }
      }
    } catch {
      return '';
    }
    if (chunks.length === 0) {
      return '';
    }
    const merged = chunks.join('\n');
    const lines = merged.split(/\r?\n/).filter((line: string) => line.trim().length > 0);
    if (lines.length <= maxLines) {
      return lines.join('\n');
    }
    return lines.slice(lines.length - maxLines).join('\n');
  }

  buildDiagnosticHeader(serverUrl: string, userRole: string): string {
    const host = serverUrl ? redactUrlToHost(serverUrl) : 'disconnected';
    return [
      `# FeedWeir HarmonyOS Client Logs (${new Date().toISOString()})`,
      `# Server: ${host}`,
      `# Role: ${userRole || 'unknown'}`,
      ''
    ].join('\n');
  }

  clearLogs(): void {
    try {
      if (this.logPath && fs.accessSync(this.logPath)) {
        fs.unlinkSync(this.logPath);
      }
      if (this.backupPath && fs.accessSync(this.backupPath)) {
        fs.unlinkSync(this.backupPath);
      }
    } catch {
      // ignore unlink errors
    }
  }
}

export const appLogger = new AppLogger();
