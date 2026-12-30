// The app's log as the page keeps it (docs/frontend.md, "State"): its newest
// lines, in order by seq, each once whether it was heard or read. One
// keeper for every part that shows them, so two parts never show two logs.

export const LOG_LINES = 2000; // as many as the server keeps

// createLog keeps the lines; get reads a path of the API.
export function createLog(get) {
  const lines = [];
  const seen = new Set(); // the seqs held: a line heard and read is one line
  const subscribers = new Set();
  let readUpTo = 0; // the last seq a read answered
  let wasRead = false;

  // add keeps a line once, in its place: one heard while the log is read,
  // or before its first read, never stands for the lines before it (a read
  // asks for what came after the last line read, not heard).
  const add = (e) => {
    if (seen.has(e.seq)) return false;
    seen.add(e.seq);
    let i = lines.length;
    while (i > 0 && lines[i - 1].seq > e.seq) i--;
    lines.splice(i, 0, e);
    if (lines.length > LOG_LINES) for (const old of lines.splice(0, lines.length - LOG_LINES)) seen.delete(old.seq);
    return true;
  };
  const tell = () => {
    for (const fn of [...subscribers]) fn();
  };

  return {
    // lines is the lines held, oldest first: read, never changed.
    lines: () => lines,
    wasRead: () => wasRead,
    heard(e) {
      if (add(e)) tell();
    },
    // read asks for the lines after the last read's. One that fails changes
    // nothing: the lines heard from now on still come.
    async read() {
      try {
        const got = (await get(`/api/log?after=${readUpTo}`)).lines ?? [];
        let added = false;
        for (const e of got) {
          readUpTo = Math.max(readUpTo, e.seq);
          added = add(e) || added;
        }
        wasRead = true;
        if (added) tell();
      } catch {
        // as it was
      }
    },
    subscribe(fn) {
      subscribers.add(fn);
      return () => subscribers.delete(fn);
    },
  };
}
