const $ = id=>document.getElementById(id);
let result;
function percent(r){
  const numerator=r.present+($('late').checked?r.late:0);
  const denominator=r.present+r.late+r.excused+r.absent+($('exempt').checked?r.exempt:0);
  return denominator ? (100*numerator/denominator).toLocaleString('pl-PL',{minimumFractionDigits:1,maximumFractionDigits:1})+'%' : '—';
}
function render(){
  if(!result)return;
  const t=result.total;
  $('percent').textContent=percent(t);
  $('counts').textContent=`${t.present} obecności · ${t.late} spóźnień · ${t.excused+t.absent} nieobecności · ${t.exempt} zwolnień`;
  $('period').textContent=result.dates.length?`${result.dates[0]} – ${result.dates.at(-1)} · ${result.rawCount} wpisów API`:'Brak wpisów';
  $('rows').replaceChildren();
  for(const r of result.rows){
    const tr=document.createElement('tr');
    for(const value of [r.name,r.present,r.late,r.excused,r.absent,r.exempt,percent(r)]){
      const td=document.createElement('td');td.textContent=value;tr.append(td);
    }
    $('rows').append(tr);
  }
  $('warnings').textContent=result.warnings.join(' ');
  $('result').hidden=false;
}
async function load(){
  $('refresh').disabled=true;$('status').textContent='Pobieranie i mapowanie danych…';
  try{
    const source = new URLSearchParams(location.search).get("source");
    if (!source) throw new Error("Uruchom dodatek z karty Librusa.");
    const tab = await browser.tabs.get(Number(source));
    if(!tab?.url || new URL(tab.url).origin!=='https://synergia.edukacja.olsztyn.eu') throw new Error('Otwórz zalogowanego Librusa w aktywnej karcie.');
    const [execution] = await browser.scripting.executeScript({target:{tabId:tab.id},world:'ISOLATED',func:collectAttendance});
    if (execution?.error) throw new Error(execution.error.message || String(execution.error));
    const data = execution?.result;
    if (data?.error) throw new Error(data.error);
    if(!data?.total)throw new Error('Brak danych z karty.');
    result=data;render();$('status').textContent='';
  }catch(e){$('status').textContent=e.message||String(e);}finally{$('refresh').disabled=false;}
}
$('refresh').addEventListener('click',load);$('late').addEventListener('change',render);$('exempt').addEventListener('change',render);load();
