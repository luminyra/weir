// csv writes rows as CSV, quoting what needs it, with a BOM so that
// spreadsheet programs read UTF-8 names right. A text cell that starts
// as a formula would (=, +, -, @, a tab or a carriage return) gets a
// leading quote, so that a name such as =HYPERLINK(…) opens as text
// rather than running; numbers are written as they are.
export function csv(header: string[], rows: (string | number)[][]): string {
  const cell = (v: string | number) => {
    let s = String(v);
    if (typeof v === "string" && /^[=+\-@\t\r]/.test(s)) s = `'${s}`;
    return /[",\n\r]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s;
  };
  return "\uFEFF" + [header, ...rows].map((r) => r.map(cell).join(",")).join("\r\n") + "\r\n";
}

// download saves text as a file the browser offers to keep.
export function download(name: string, text: string, type = "text/csv;charset=utf-8") {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
