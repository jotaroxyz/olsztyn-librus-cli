async function collectAttendance() {
  try {
  const base = '/gateway/api/2.0/';
  async function get(path) {
    const url = new URL(path, 'https://synergia.edukacja.olsztyn.eu');
    if (url.origin !== 'https://synergia.edukacja.olsztyn.eu') throw new Error('Nieprawidłowa domena.');
    // Firefox: use the actual page window's fetch, not the extension fetch.
    const page = window.wrappedJSObject;
    if (!page || typeof page.fetch !== 'function') throw new Error('Brak dostępu do fetch strony.');
    const options = cloneInto({credentials:'same-origin'}, page);
    const response = await page.fetch.call(page, url.href, options);
    const status = response.status;
    if (!response.ok) throw new Error(`HTTP ${status}: ${path} (fetch strony, ${location.pathname})`);
    // Copy only text across compartments; parse JSON in the isolated world.
    const body = await response.text();
    const r = {ok:true, status, text:async()=>String(body), json:async()=>JSON.parse(String(body))};
    if (!r.ok) throw new Error(`HTTP ${r.status}: ${path}`);
    return r;
  }
  const data = await (await get(base+'Attendances?showPresences=true')).json();
  if (!Array.isArray(data.Attendances)) throw new Error('Brak listy Attendances. Zaloguj się ponownie.');
  const records = data.Attendances;
  const names = new Map(), conflicts = new Set(), warnings = [];
  function add(id, name) {
    if (id == null || !name) return;
    id = String(id); name = name.trim();
    if (names.has(id) && names.get(id) !== name) conflicts.add(id);
    else names.set(id,name);
  }
  const byId = new Map(records.map(a=>[String(a.Id),a]));
  // Match the student's own HTML absence entries to API records by entry ID.
  try {
    const html = await (await get('/przegladaj_nb/uczen')).text();
    const doc = new DOMParser().parseFromString(html,'text/html');
    for (const a of doc.querySelectorAll('a.ocena[title][onclick]')) {
      const id = a.getAttribute('onclick').match(/przegladaj_nb\/szczegoly\/(\d+)/)?.[1];
      const entry = byId.get(id);
      const tip = new DOMParser().parseFromString(a.title,'text/html');
      const name = tip.body.textContent.match(/Lekcja:\s*(.*?)\s*Temat zajęć:/s)?.[1];
      if (entry && name) add(entry.Lesson?.Id,name);
    }
  } catch(e) { warnings.push('Nie udało się odczytać nazw z HTML.'); }
  function monday(date) {
    const d = new Date(date+'T12:00:00Z');
    d.setUTCDate(d.getUTCDate()-((d.getUTCDay()+6)%7));
    return d.toISOString().slice(0,10);
  }
  const weeks = [...new Set(records.map(a=>a.Date).filter(d=>/^\d{4}-\d{2}-\d{2}$/.test(d)).map(monday))].sort().reverse();
  // Only fetch weekly plans while there are unresolved IDs; sequential, no retries.
  for (const week of weeks) {
    if (!records.some(a=>!names.has(String(a.Lesson?.Id)))) break;
    try {
      const t = await (await get(base+'Timetables?weekStart='+week)).json();
      for (const slots of Object.values(t.Timetable || {})) {
        for (const entry of slots.flat()) add(entry.Lesson?.Id,entry.Subject?.Name);
      }
    } catch(e) { warnings.push('Nie udało się pobrać planu: '+week); break; }
    await new Promise(resolve=>setTimeout(resolve,250));
  }
  // Do not silently count conflicting records as two lessons.
  const unique = new Map(), ambiguous = new Set();
  for (const a of records) {
    const key = `${a.Date}|${a.LessonNo}|${a.Lesson?.Id}`;
    if (unique.has(key) && String(unique.get(key).Type?.Id)!==String(a.Type?.Id)) ambiguous.add(key);
    else unique.set(key,a);
  }
  const rows = new Map(), total = {name:'Ogółem',present:0,late:0,excused:0,absent:0,exempt:0,unknown:0};
  const blank = name=>({name,present:0,late:0,excused:0,absent:0,exempt:0,unknown:0});
  const types = {'100':'present','2':'late','3':'excused','1':'absent','4':'exempt'};
  for (const [key,a] of unique) {
    const id = String(a.Lesson?.Id);
    const name = !conflicts.has(id) && names.has(id) ? names.get(id) : `Nieznany przedmiot (${id})`;
    if (!rows.has(name)) rows.set(name,blank(name));
    const type = ambiguous.has(key) ? 'unknown' : (types[String(a.Type?.Id)] || 'unknown');
    rows.get(name)[type]++; total[type]++;
  }
  if (records.length !== unique.size) warnings.push(`Pominięte powtórzenia: ${records.length-unique.size}.`);
  if (ambiguous.size) warnings.push(`Sprzeczne wpisy: ${ambiguous.size}. Wyłączono z procentu.`);
  if (total.unknown) warnings.push('Nieznane lub sprzeczne typy wyłączono z procentu.');
  if ([...rows.keys()].some(x=>x.startsWith('Nieznany przedmiot'))) warnings.push('Nie wszystkie ID udało się przypisać do nazw. Są uwzględnione w sumie.');
  return {rows:[...rows.values()].sort((a,b)=>a.name.localeCompare(b.name,'pl')),total,warnings,dates:records.map(a=>a.Date).filter(Boolean).sort(),rawCount:records.length};
  } catch (e) { return {error: e.message || String(e)}; }
}
