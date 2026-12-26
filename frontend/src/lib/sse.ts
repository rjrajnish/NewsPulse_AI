export interface SSEEvent { event: string; data: string }

/** Parses server-sent events from text that may be cut at any point. */
export class SSEParser {
  private buffer = '';

  push(chunk: string): SSEEvent[] {
    this.buffer += chunk;
    const events: SSEEvent[] = [];
    for (;;) {
      const end = /\r?\n\r?\n/.exec(this.buffer);
      if (!end) return events;
      const block = this.buffer.slice(0, end.index);
      this.buffer = this.buffer.slice(end.index + end[0].length);
      let event = 'message';
      const data: string[] = [];
      for (const line of block.split(/\r?\n/)) {
        const match = /^(event|data): ?(.*)$/.exec(line);
        if (match?.[1] === 'event') event = match[2] ?? '';
        else if (match) data.push(match[2] ?? '');
      }
      if (data.length > 0) events.push({ event, data: data.join('\n') });
    }
  }
}
