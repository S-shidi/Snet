declare module "@xterm/xterm" {
  export type IDisposable = { dispose(): void };
  export interface TerminalOptions {
    cursorBlink?: boolean;
    cursorStyle?: string;
    fontFamily?: string;
    fontSize?: number;
    lineHeight?: number;
    scrollback?: number;
    theme?: Record<string, string>;
    allowProposedApi?: boolean;
  }
  export class Terminal {
    constructor(options?: TerminalOptions);
    cols: number;
    rows: number;
    open(parent: HTMLElement): void;
    loadAddon(addon: unknown): void;
    write(data: string | Uint8Array, callback?: () => void): void;
    writeln(data: string): void;
    focus(): void;
    clear(): void;
    dispose(): void;
    onData(cb: (data: string) => void): IDisposable;
    onResize(cb: (size: { cols: number; rows: number }) => void): IDisposable;
  }
}

declare module "@xterm/addon-fit" {
  export class FitAddon {
    fit(): void;
    proposeDimensions(): { cols: number; rows: number } | undefined;
  }
}
