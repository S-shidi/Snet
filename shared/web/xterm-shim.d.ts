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
    options: TerminalOptions;
    write(data: string | Uint8Array, callback?: () => void): void;
    writeln(data: string): void;
    focus(): void;
    clear(): void;
    dispose(): void;
    hasSelection(): boolean;
    getSelection(): string;
    clearSelection(): void;
    selectAll(): void;
    attachCustomKeyEventHandler(cb: (event: KeyboardEvent) => boolean): void;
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

declare module "@xterm/addon-search" {
  export interface ISearchOptions {
    regex?: boolean;
    wholeWord?: boolean;
    caseSensitive?: boolean;
    incremental?: boolean;
    decorations?: {
      matchBackground?: string;
      matchBorder?: string;
      matchOverviewRuler: string;
      activeMatchBackground?: string;
      activeMatchBorder?: string;
      activeMatchColorOverviewRuler: string;
    };
  }
  export interface ISearchResultChangeEvent {
    resultIndex: number;
    resultCount: number;
  }
  export type IDisposable = { dispose(): void };
  export class SearchAddon {
    constructor(options?: { highlightLimit?: number });
    findNext(term: string, options?: ISearchOptions): boolean;
    findPrevious(term: string, options?: ISearchOptions): boolean;
    clearDecorations(): void;
    clearActiveDecoration(): void;
    onDidChangeResults: (cb: (event: ISearchResultChangeEvent) => void) => IDisposable;
  }
}
