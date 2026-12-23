// Lightweight VT100 / ANSI screen-buffer terminal emulator for Cloud Harness.
// Handles streaming UTF-8, CSI/OSC/ESC sequences, 16/256/truecolor SGR,
// scrollback, alternate screen buffer, and interactive key encoding.

export interface CellStyle {
  fg?: string; // CSS class token (e.g. "ansi-fg-2") or "rgb(r,g,b)"
  bg?: string;
  bold?: boolean;
  dim?: boolean;
  italic?: boolean;
  underline?: boolean;
  inverse?: boolean;
}

interface Cell {
  ch: string;
  style: CellStyle;
  spacer?: boolean;
}

export interface RenderedSpan {
  text: string;
  style: CellStyle;
  cursor?: boolean;
}

export interface RenderedLine {
  key: number;
  spans: RenderedSpan[];
}

export interface TerminalSnapshot {
  cols: number;
  rows: number;
  cursorRow: number;
  cursorCol: number;
  cursorVisible: boolean;
  title: string;
  altScreen: boolean;
  appCursor: boolean;
  bracketedPaste: boolean;
  lines: RenderedLine[];
}

const EMPTY_STYLE: CellStyle = {};
const MAX_SCROLLBACK = 800;

function sameStyle(a: CellStyle, b: CellStyle): boolean {
  return a === b || (
    a.fg === b.fg
    && a.bg === b.bg
    && Boolean(a.bold) === Boolean(b.bold)
    && Boolean(a.dim) === Boolean(b.dim)
    && Boolean(a.italic) === Boolean(b.italic)
    && Boolean(a.underline) === Boolean(b.underline)
    && Boolean(a.inverse) === Boolean(b.inverse)
  );
}

function isWideCodePoint(cp: number): boolean {
  return (
    (cp >= 0x1100 && cp <= 0x115f)
    || (cp >= 0x2e80 && cp <= 0xa4cf && cp !== 0x303f)
    || (cp >= 0xac00 && cp <= 0xd7a3)
    || (cp >= 0xf900 && cp <= 0xfaff)
    || (cp >= 0xfe10 && cp <= 0xfe19)
    || (cp >= 0xfe30 && cp <= 0xfe6f)
    || (cp >= 0xff00 && cp <= 0xff60)
    || (cp >= 0xffe0 && cp <= 0xffe6)
    || (cp >= 0x1f300 && cp <= 0x1f9ff)
    || (cp >= 0x20000 && cp <= 0x3fffd)
  );
}

function color256ToRGB(n: number): string {
  if (n < 16) return `ansi-${n}`;
  if (n >= 232) {
    const v = 8 + (n - 232) * 10;
    return `rgb(${v}, ${v}, ${v})`;
  }
  const idx = n - 16;
  const levels = [0, 95, 135, 175, 215, 255];
  const r = levels[Math.floor(idx / 36) % 6];
  const g = levels[Math.floor(idx / 6) % 6];
  const b = levels[idx % 6];
  return `rgb(${r}, ${g}, ${b})`;
}

interface ScreenBuffer {
  grid: Cell[][];
  scrollback: Cell[][];
  row: number;
  col: number;
  savedRow: number;
  savedCol: number;
  scrollTop: number;
  scrollBottom: number;
  pendingWrap: boolean;
}

function makeEmptyRow(cols: number, style: CellStyle = EMPTY_STYLE): Cell[] {
  const row: Cell[] = new Array(cols);
  for (let i = 0; i < cols; i++) row[i] = { ch: ' ', style };
  return row;
}

function makeBuffer(cols: number, rows: number): ScreenBuffer {
  const grid: Cell[][] = new Array(rows);
  for (let r = 0; r < rows; r++) grid[r] = makeEmptyRow(cols);
  return {
    grid,
    scrollback: [],
    row: 0,
    col: 0,
    savedRow: 0,
    savedCol: 0,
    scrollTop: 0,
    scrollBottom: rows - 1,
    pendingWrap: false,
  };
}

type ParserState = 'normal' | 'esc' | 'esc_charset' | 'csi' | 'osc' | 'osc_esc';

export class TerminalEmulator {
  cols: number;
  rows: number;
  title = '';
  cursorVisible = true;
  appCursor = false;
  bracketedPaste = false;

  private main: ScreenBuffer;
  private alt: ScreenBuffer;
  private useAlt = false;
  private style: CellStyle = EMPTY_STYLE;
  private state: ParserState = 'normal';
  private csiBuf = '';
  private oscBuf = '';
  private decoder = new TextDecoder('utf-8');

  constructor(cols = 80, rows = 24) {
    this.cols = Math.max(20, cols);
    this.rows = Math.max(5, rows);
    this.main = makeBuffer(this.cols, this.rows);
    this.alt = makeBuffer(this.cols, this.rows);
  }

  private get buf(): ScreenBuffer {
    return this.useAlt ? this.alt : this.main;
  }

  reset() {
    this.main = makeBuffer(this.cols, this.rows);
    this.alt = makeBuffer(this.cols, this.rows);
    this.useAlt = false;
    this.style = EMPTY_STYLE;
    this.state = 'normal';
    this.csiBuf = '';
    this.oscBuf = '';
    this.cursorVisible = true;
    this.appCursor = false;
    this.bracketedPaste = false;
    this.title = '';
    this.decoder = new TextDecoder('utf-8');
  }

  resize(cols: number, rows: number) {
    const nextCols = Math.max(20, Math.min(400, Math.floor(cols)));
    const nextRows = Math.max(5, Math.min(150, Math.floor(rows)));
    if (nextCols === this.cols && nextRows === this.rows) return;
    this.cols = nextCols;
    this.rows = nextRows;
    for (const buf of [this.main, this.alt]) {
      // Keep the cursor and recent output visible when the active screen shrinks.
      // The main buffer can preserve displaced rows without inserting fake PTY output.
      const top = buf === this.main ? Math.max(0, buf.row - nextRows + 1) : 0;
      if (top) {
        buf.scrollback.push(...buf.grid.slice(0, top));
        if (buf.scrollback.length > MAX_SCROLLBACK) buf.scrollback.splice(0, buf.scrollback.length - MAX_SCROLLBACK);
      }
      const nextGrid: Cell[][] = [];
      for (let r = 0; r < nextRows; r++) {
        const old = buf.grid[r + top];
        if (old) {
          const row = old.slice(0, nextCols);
          while (row.length < nextCols) row.push({ ch: ' ', style: EMPTY_STYLE });
          nextGrid.push(row);
        } else {
          nextGrid.push(makeEmptyRow(nextCols));
        }
      }
      buf.grid = nextGrid;
      buf.row = Math.min(buf.row - top, nextRows - 1);
      buf.col = Math.min(buf.col, nextCols - 1);
      buf.savedRow = Math.max(0, Math.min(buf.savedRow - top, nextRows - 1));
      buf.savedCol = Math.min(buf.savedCol, nextCols - 1);
      buf.scrollTop = 0;
      buf.scrollBottom = nextRows - 1;
      buf.pendingWrap = false;
    }
  }

  writeBytes(bytes: Uint8Array) {
    if (bytes.byteLength === 0) return;
    this.write(this.decoder.decode(bytes, { stream: true }));
  }

  write(text: string) {
    for (const ch of text) {
      this.consumeChar(ch);
    }
  }

  private consumeChar(ch: string) {
    const code = ch.charCodeAt(0);
    switch (this.state) {
      case 'normal':
        if (code === 0x1b) {
          this.state = 'esc';
          return;
        }
        if (code === 0x0d) { // \r
          this.buf.col = 0;
          this.buf.pendingWrap = false;
          return;
        }
        if (code === 0x0a || code === 0x0b || code === 0x0c) { // \n, VT, FF
          this.lineFeed();
          return;
        }
        if (code === 0x08) { // \b
          if (this.buf.pendingWrap) {
            this.buf.pendingWrap = false;
          } else if (this.buf.col > 0) {
            this.buf.col -= 1;
          }
          return;
        }
        if (code === 0x09) { // \t
          this.buf.pendingWrap = false;
          const nextTab = Math.min(this.cols - 1, (Math.floor(this.buf.col / 8) + 1) * 8);
          this.buf.col = nextTab;
          return;
        }
        if (code === 0x07 || code === 0x00 || code === 0x0e || code === 0x0f) {
          return;
        }
        if (code < 0x20) return;
        this.putPrintable(ch);
        return;

      case 'esc':
        if (ch === '[') {
          this.state = 'csi';
          this.csiBuf = '';
        } else if (ch === ']') {
          this.state = 'osc';
          this.oscBuf = '';
        } else if (ch === '(' || ch === ')' || ch === '*' || ch === '+' || ch === '#') {
          this.state = 'esc_charset';
        } else if (ch === '7') {
          this.buf.savedRow = this.buf.row;
          this.buf.savedCol = this.buf.col;
          this.state = 'normal';
        } else if (ch === '8') {
          this.buf.row = Math.min(this.rows - 1, this.buf.savedRow);
          this.buf.col = Math.min(this.cols - 1, this.buf.savedCol);
          this.buf.pendingWrap = false;
          this.state = 'normal';
        } else if (ch === 'M') {
          this.reverseIndex();
          this.state = 'normal';
        } else if (ch === 'D') {
          this.lineFeed();
          this.state = 'normal';
        } else if (ch === 'E') {
          this.buf.col = 0;
          this.lineFeed();
          this.state = 'normal';
        } else if (ch === 'c') {
          this.reset();
        } else {
          this.state = 'normal';
        }
        return;

      case 'esc_charset':
        this.state = 'normal';
        return;

      case 'osc':
        if (code === 0x07) {
          this.finishOsc();
          this.state = 'normal';
        } else if (code === 0x1b) {
          this.state = 'osc_esc';
        } else if (this.oscBuf.length < 2048) {
          this.oscBuf += ch;
        }
        return;

      case 'osc_esc':
        if (ch === '\\') {
          this.finishOsc();
        }
        this.state = 'normal';
        return;

      case 'csi':
        if (code >= 0x40 && code <= 0x7e) {
          this.execCSI(this.csiBuf, ch);
          this.state = 'normal';
          this.csiBuf = '';
        } else if (this.csiBuf.length < 128) {
          this.csiBuf += ch;
        } else {
          this.state = 'normal';
          this.csiBuf = '';
        }
        return;
    }
  }

  private finishOsc() {
    const semi = this.oscBuf.indexOf(';');
    if (semi > 0) {
      const cmd = this.oscBuf.slice(0, semi);
      if (cmd === '0' || cmd === '2') {
        this.title = this.oscBuf.slice(semi + 1).trim();
      }
    }
    this.oscBuf = '';
  }

  private putPrintable(ch: string) {
    const cp = ch.codePointAt(0) ?? 0;
    const line = this.buf.grid[this.buf.row];
    let previous = (this.buf.pendingWrap ? this.buf.col : this.buf.col - 1);
    if (line[previous]?.spacer) previous--;
    const previousCell = line[previous];
    // Combining marks belong to the preceding cell, also across SSE chunks.
    // Joiners/modifiers should not move the cursor or push a pending wrap either.
    const combining = /\p{Mark}/u.test(ch) || cp === 0x200c || cp === 0x200d || (cp >= 0x1f3fb && cp <= 0x1f3ff);
    const joinedEmoji = previousCell?.ch.endsWith('\u200d') && /\p{Extended_Pictographic}/u.test(ch);
    if (combining || joinedEmoji) {
      if (previousCell) previousCell.ch += ch;
      return;
    }
    const width = isWideCodePoint(cp) ? 2 : 1;
    if (this.buf.pendingWrap || (width === 2 && this.buf.col === this.cols - 1)) {
      this.buf.col = 0;
      this.lineFeed();
    }
    const targetLine = this.buf.grid[this.buf.row];
    targetLine[this.buf.col] = { ch, style: this.style };
    if (width === 2 && this.buf.col + 1 < this.cols) {
      targetLine[this.buf.col + 1] = { ch: '', style: this.style, spacer: true };
    }
    if (this.buf.col + width >= this.cols) {
      this.buf.col = this.cols - 1;
      this.buf.pendingWrap = true;
    } else {
      this.buf.col += width;
    }
  }

  private lineFeed() {
    this.buf.pendingWrap = false;
    if (this.buf.row === this.buf.scrollBottom) {
      this.scrollUp(1);
    } else if (this.buf.row < this.rows - 1) {
      this.buf.row += 1;
    }
  }

  private reverseIndex() {
    this.buf.pendingWrap = false;
    if (this.buf.row === this.buf.scrollTop) {
      this.scrollDown(1);
    } else if (this.buf.row > 0) {
      this.buf.row -= 1;
    }
  }

  private scrollUp(count: number) {
    const top = this.buf.scrollTop;
    const bottom = this.buf.scrollBottom;
    const n = Math.min(count, bottom - top + 1);
    for (let i = 0; i < n; i++) {
      const removed = this.buf.grid.splice(top, 1)[0];
      if (!this.useAlt && top === 0 && bottom === this.rows - 1 && removed) {
        this.buf.scrollback.push(removed);
        if (this.buf.scrollback.length > MAX_SCROLLBACK) {
          this.buf.scrollback.shift();
        }
      }
      this.buf.grid.splice(bottom, 0, makeEmptyRow(this.cols));
    }
  }

  private scrollDown(count: number) {
    const top = this.buf.scrollTop;
    const bottom = this.buf.scrollBottom;
    const n = Math.min(count, bottom - top + 1);
    for (let i = 0; i < n; i++) {
      this.buf.grid.splice(bottom, 1);
      this.buf.grid.splice(top, 0, makeEmptyRow(this.cols));
    }
  }

  private execCSI(raw: string, cmd: string) {
    const isPrivate = raw.startsWith('?');
    const clean = isPrivate || raw.startsWith('>') || raw.startsWith('!') ? raw.slice(1) : raw;
    const params = clean === '' ? [] : clean.split(';').map(part => {
      const num = parseInt(part, 10);
      return Number.isNaN(num) ? 0 : num;
    });
    const p1 = (def: number) => (params[0] && params[0] > 0 ? params[0] : def);
    const p2 = (def: number) => (params[1] && params[1] > 0 ? params[1] : def);

    if (isPrivate) {
      if (cmd === 'h' || cmd === 'l') {
        const enable = cmd === 'h';
        for (const mode of params) {
          if (mode === 1) this.appCursor = enable;
          else if (mode === 25) this.cursorVisible = enable;
          else if (mode === 2004) this.bracketedPaste = enable;
          else if (mode === 1049 || mode === 1047 || mode === 47) {
            if (enable && !this.useAlt) {
              this.alt = makeBuffer(this.cols, this.rows);
              this.useAlt = true;
            } else if (!enable && this.useAlt) {
              this.useAlt = false;
            }
          }
        }
      }
      return;
    }

    switch (cmd) {
      case 'A':
        this.buf.pendingWrap = false;
        this.buf.row = Math.max(this.buf.scrollTop, this.buf.row - p1(1));
        break;
      case 'B':
        this.buf.pendingWrap = false;
        this.buf.row = Math.min(this.buf.scrollBottom, this.buf.row + p1(1));
        break;
      case 'C':
        this.buf.pendingWrap = false;
        this.buf.col = Math.min(this.cols - 1, this.buf.col + p1(1));
        break;
      case 'D':
        this.buf.pendingWrap = false;
        this.buf.col = Math.max(0, this.buf.col - p1(1));
        break;
      case 'E':
        this.buf.pendingWrap = false;
        this.buf.row = Math.min(this.rows - 1, this.buf.row + p1(1));
        this.buf.col = 0;
        break;
      case 'F':
        this.buf.pendingWrap = false;
        this.buf.row = Math.max(0, this.buf.row - p1(1));
        this.buf.col = 0;
        break;
      case 'G':
        this.buf.pendingWrap = false;
        this.buf.col = Math.max(0, Math.min(this.cols - 1, p1(1) - 1));
        break;
      case 'd':
        this.buf.pendingWrap = false;
        this.buf.row = Math.max(0, Math.min(this.rows - 1, p1(1) - 1));
        break;
      case 'H':
      case 'f':
        this.buf.pendingWrap = false;
        this.buf.row = Math.max(0, Math.min(this.rows - 1, p1(1) - 1));
        this.buf.col = Math.max(0, Math.min(this.cols - 1, p2(1) - 1));
        break;
      case 'J': {
        const mode = params[0] || 0;
        if (mode === 0) {
          this.eraseLine(this.buf.row, this.buf.col, this.cols);
          for (let r = this.buf.row + 1; r < this.rows; r++) this.buf.grid[r] = makeEmptyRow(this.cols);
        } else if (mode === 1) {
          for (let r = 0; r < this.buf.row; r++) this.buf.grid[r] = makeEmptyRow(this.cols);
          this.eraseLine(this.buf.row, 0, this.buf.col + 1);
        } else if (mode === 2) {
          for (let r = 0; r < this.rows; r++) this.buf.grid[r] = makeEmptyRow(this.cols);
        } else if (mode === 3) {
          this.buf.scrollback = [];
        }
        break;
      }
      case 'K': {
        const mode = params[0] || 0;
        if (mode === 0) this.eraseLine(this.buf.row, this.buf.col, this.cols);
        else if (mode === 1) this.eraseLine(this.buf.row, 0, this.buf.col + 1);
        else if (mode === 2) this.buf.grid[this.buf.row] = makeEmptyRow(this.cols);
        break;
      }
      case 'X': {
        const count = p1(1);
        this.eraseLine(this.buf.row, this.buf.col, Math.min(this.cols, this.buf.col + count));
        break;
      }
      case 'P': {
        const n = Math.min(p1(1), this.cols - this.buf.col);
        const line = this.buf.grid[this.buf.row];
        line.splice(this.buf.col, n);
        while (line.length < this.cols) line.push({ ch: ' ', style: EMPTY_STYLE });
        break;
      }
      case '@': {
        const n = Math.min(p1(1), this.cols - this.buf.col);
        const line = this.buf.grid[this.buf.row];
        for (let i = 0; i < n; i++) line.splice(this.buf.col, 0, { ch: ' ', style: EMPTY_STYLE });
        line.length = this.cols;
        break;
      }
      case 'L': {
        if (this.buf.row >= this.buf.scrollTop && this.buf.row <= this.buf.scrollBottom) {
          const n = Math.min(p1(1), this.buf.scrollBottom - this.buf.row + 1);
          for (let i = 0; i < n; i++) {
            this.buf.grid.splice(this.buf.scrollBottom, 1);
            this.buf.grid.splice(this.buf.row, 0, makeEmptyRow(this.cols));
          }
        }
        break;
      }
      case 'M': {
        if (this.buf.row >= this.buf.scrollTop && this.buf.row <= this.buf.scrollBottom) {
          const n = Math.min(p1(1), this.buf.scrollBottom - this.buf.row + 1);
          for (let i = 0; i < n; i++) {
            this.buf.grid.splice(this.buf.row, 1);
            this.buf.grid.splice(this.buf.scrollBottom, 0, makeEmptyRow(this.cols));
          }
        }
        break;
      }
      case 'S':
        this.scrollUp(p1(1));
        break;
      case 'T':
        this.scrollDown(p1(1));
        break;
      case 'r': {
        const top = Math.max(0, Math.min(this.rows - 1, p1(1) - 1));
        const bottom = Math.max(top, Math.min(this.rows - 1, p2(this.rows) - 1));
        this.buf.scrollTop = top;
        this.buf.scrollBottom = bottom;
        this.buf.row = 0;
        this.buf.col = 0;
        this.buf.pendingWrap = false;
        break;
      }
      case 's':
        this.buf.savedRow = this.buf.row;
        this.buf.savedCol = this.buf.col;
        break;
      case 'u':
        this.buf.row = Math.min(this.rows - 1, this.buf.savedRow);
        this.buf.col = Math.min(this.cols - 1, this.buf.savedCol);
        this.buf.pendingWrap = false;
        break;
      case 'm':
        this.applySGR(params.length ? params : [0]);
        break;
    }
  }

  private eraseLine(row: number, from: number, to: number) {
    const line = this.buf.grid[row];
    for (let c = Math.max(0, from); c < Math.min(this.cols, to); c++) {
      line[c] = { ch: ' ', style: EMPTY_STYLE };
    }
  }

  private applySGR(params: number[]) {
    const next: CellStyle = { ...this.style };
    for (let i = 0; i < params.length; i++) {
      const p = params[i];
      if (p === 0) {
        delete next.fg;
        delete next.bg;
        delete next.bold;
        delete next.dim;
        delete next.italic;
        delete next.underline;
        delete next.inverse;
      } else if (p === 1) next.bold = true;
      else if (p === 2) next.dim = true;
      else if (p === 3) next.italic = true;
      else if (p === 4) next.underline = true;
      else if (p === 7) next.inverse = true;
      else if (p === 22) { delete next.bold; delete next.dim; }
      else if (p === 23) delete next.italic;
      else if (p === 24) delete next.underline;
      else if (p === 27) delete next.inverse;
      else if (p >= 30 && p <= 37) next.fg = `ansi-${p - 30}`;
      else if (p === 39) delete next.fg;
      else if (p >= 40 && p <= 47) next.bg = `ansi-${p - 40}`;
      else if (p === 49) delete next.bg;
      else if (p >= 90 && p <= 97) next.fg = `ansi-${p - 90 + 8}`;
      else if (p >= 100 && p <= 107) next.bg = `ansi-${p - 100 + 8}`;
      else if (p === 38 || p === 48) {
        const isFg = p === 38;
        const mode = params[i + 1];
        if (mode === 5 && i + 2 < params.length) {
          const val = color256ToRGB(params[i + 2]);
          if (isFg) next.fg = val; else next.bg = val;
          i += 2;
        } else if (mode === 2 && i + 4 < params.length) {
          const val = `rgb(${params[i + 2]}, ${params[i + 3]}, ${params[i + 4]})`;
          if (isFg) next.fg = val; else next.bg = val;
          i += 4;
        }
      }
    }
    this.style = next;
  }

  snapshot(): TerminalSnapshot {
    const buf = this.buf;
    const allRows = this.useAlt ? buf.grid : [...buf.scrollback, ...buf.grid];
    const activeStart = this.useAlt ? 0 : buf.scrollback.length;
    const cursorAbsRow = activeStart + buf.row;

    // Trim trailing completely empty rows below cursor in main buffer to keep scrolling crisp.
    let lastRow = allRows.length - 1;
    if (!this.useAlt) {
      while (lastRow > cursorAbsRow && allRows[lastRow].every(c => c.ch === ' ' && !c.style.bg && !c.style.inverse)) {
        lastRow -= 1;
      }
    }

    const lines: RenderedLine[] = [];
    for (let r = 0; r <= lastRow; r++) {
      const row = allRows[r];
      const hasCursor = this.cursorVisible && r === cursorAbsRow;
      let lastCol = row.length - 1;
      while (lastCol >= 0 && (!hasCursor || lastCol > buf.col) && row[lastCol].ch === ' ' && !row[lastCol].style.bg && !row[lastCol].style.inverse) {
        lastCol -= 1;
      }
      if (hasCursor && buf.col > lastCol) lastCol = Math.min(row.length - 1, buf.col);

      const spans: RenderedSpan[] = [];
      for (let c = 0; c <= lastCol; c++) {
        const cell = row[c];
        if (cell.spacer) continue;
        const isCursor = hasCursor && c === buf.col;
        const prev = spans[spans.length - 1];
        if (prev && !prev.cursor && !isCursor && sameStyle(prev.style, cell.style)) {
          prev.text += cell.ch;
        } else {
          spans.push({ text: cell.ch, style: cell.style, cursor: isCursor || undefined });
        }
      }
      if (spans.length === 0) {
        spans.push({ text: ' ', style: EMPTY_STYLE });
      }
      lines.push({ key: r, spans });
    }

    return {
      cols: this.cols,
      rows: this.rows,
      cursorRow: buf.row,
      cursorCol: buf.col,
      cursorVisible: this.cursorVisible,
      title: this.title,
      altScreen: this.useAlt,
      appCursor: this.appCursor,
      bracketedPaste: this.bracketedPaste,
      lines,
    };
  }
}

export interface KeyLikeForTerminal {
  key: string;
  ctrlKey: boolean;
  altKey: boolean;
  metaKey: boolean;
  shiftKey: boolean;
}

export function encodeTerminalKey(event: KeyLikeForTerminal, options: { appCursor?: boolean } = {}): string | undefined {
  if (event.metaKey) return undefined;
  const app = Boolean(options.appCursor);
  if (event.ctrlKey && !event.altKey) {
    if (event.key.length === 1) {
      const upper = event.key.toUpperCase();
      const code = upper.charCodeAt(0);
      if (code >= 64 && code <= 95) { // Ctrl+@ .. Ctrl+_ (includes A..Z -> 1..26)
        return String.fromCharCode(code - 64);
      }
      if (event.key === ' ') return '\x00';
      if (event.key === '/') return '\x1f';
    }
  }
  switch (event.key) {
    case 'Enter': return '\r';
    case 'Backspace': return '\x7f';
    case 'Tab': return event.shiftKey ? '\x1b[Z' : '\t';
    case 'Escape': return '\x1b';
    case 'ArrowUp': return app ? '\x1bOA' : '\x1b[A';
    case 'ArrowDown': return app ? '\x1bOB' : '\x1b[B';
    case 'ArrowRight': return app ? '\x1bOC' : '\x1b[C';
    case 'ArrowLeft': return app ? '\x1bOD' : '\x1b[D';
    case 'Home': return app ? '\x1bOH' : '\x1b[H';
    case 'End': return app ? '\x1bOF' : '\x1b[F';
    case 'Delete': return '\x1b[3~';
    case 'Insert': return '\x1b[2~';
    case 'PageUp': return '\x1b[5~';
    case 'PageDown': return '\x1b[6~';
    case 'F1': return '\x1bOP';
    case 'F2': return '\x1bOQ';
    case 'F3': return '\x1bOR';
    case 'F4': return '\x1bOS';
    case 'F5': return '\x1b[15~';
    case 'F6': return '\x1b[17~';
    case 'F7': return '\x1b[18~';
    case 'F8': return '\x1b[19~';
    case 'F9': return '\x1b[20~';
    case 'F10': return '\x1b[21~';
    case 'F11': return '\x1b[23~';
    case 'F12': return '\x1b[24~';
  }
  if (event.key.length === 1) {
    return event.altKey ? `\x1b${event.key}` : event.key;
  }
  return undefined;
}
