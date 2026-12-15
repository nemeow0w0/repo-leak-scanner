// ใช้ textContent เท่านั้น: ชื่อไฟล์มาจาก repo คนอื่น ถ้าใช้ innerHTML อาจโดนฝังสคริปต์ (XSS)
const short = (repo) => repo.replace("https://github.com/", "");
const time = (value) => new Date(value).toLocaleString("th-TH", { dateStyle: "short", timeStyle: "short" });

function cell(content, className) {
  const td = document.createElement("td");
  td.append(content);
  if (className) td.className = className;
  return td;
}

function fill(id, rows, columns, emptyText) {
  const body = document.getElementById(id);
  body.replaceChildren();
  if (rows.length === 0) {
    const td = cell(emptyText);
    td.colSpan = columns;
    const tr = document.createElement("tr");
    tr.append(td);
    body.append(tr);
    return;
  }
  for (const cells of rows) {
    const tr = document.createElement("tr");
    tr.append(...cells);
    body.append(tr);
  }
}

function commitLink(f) {
  const a = document.createElement("a");
  a.href = `${f.repo}/commit/${encodeURIComponent(f.commit)}`;
  a.rel = "noreferrer";
  a.textContent = f.commit.slice(0, 7);
  return a;
}

async function get(path) {
  const res = await fetch(path);
  if (!res.ok) throw new Error(`${path} ตอบ ${res.status}`);
  return res.json();
}

async function load() {
  const summary = document.getElementById("summary");
  try {
    const [findings, scans] = await Promise.all([get("api/findings"), get("api/scans")]);
    fill("findings", findings.map((f) => [
      cell(short(f.repo)), cell(f.rule), cell(`${f.file}:${f.line}`, "file"), cell(commitLink(f)), cell(time(f.firstSeen)),
    ]), 5, "ยังไม่เจอรหัสที่หลุด");
    fill("scans", scans.map((s) => [
      cell(time(s.startedAt)), cell(short(s.repo)), cell(s.status, s.status), cell(String(s.found)), cell(String(s.newFound)), cell(s.error ?? "", "file"),
    ]), 6, "ยังไม่เคยสแกน");
    summary.textContent = scans.length ? `สแกนล่าสุด ${time(scans[0].startedAt)}` : "ยังไม่เคยสแกน";
  } catch (err) {
    summary.textContent = `โหลดข้อมูลไม่สำเร็จ: ${err.message}`;
    summary.className = "failed";
  }
}

load();
