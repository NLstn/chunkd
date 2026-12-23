import { useState } from 'react';
import type { FormEvent } from 'react';
import { api } from './api';
import type { Server, Job, JavaRuntime, MinecraftVersion } from './api';

export default function ServerPanel({ servers, jobs, loaded, changed }: { servers: Server[]; jobs: Job[]; loaded: boolean; changed: () => Promise<void> }) {
  const [creating, setCreating] = useState(false);
  const [runtimes, setRuntimes] = useState<JavaRuntime[]>([]);
  const [versions, setVersions] = useState<MinecraftVersion[]>([]);
  const [catalogFailed,setCatalogFailed]=useState(false);
  const [catalogLoading,setCatalogLoading]=useState(false);
  const [software,setSoftware]=useState<'vanilla'|'paper'>('vanilla');
  const [version,setVersion]=useState('');
  const [java,setJava]=useState('');
  const requirement=versions.find(v=>v.ID===version)?.RequiredJava;
  const compatible=requirement===undefined?[]:runtimes.filter(r=>r.Major>=requirement).sort((a,b)=>a.Major-b.Major);
  const selectedJava=compatible.some(r=>r.Path===java)?java:compatible[0]?.Path??'';
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [trackedJob,setTrackedJob]=useState<number|null>(null);
  const jobResult=jobs.find(j=>j.ID===trackedJob);
  const assigned = new Set(servers.map(s => s.Port));
  let suggestedPort = 25565;
  while (assigned.has(suggestedPort)) suggestedPort++;

  async function loadVersions(provider: 'vanilla'|'paper', detect: boolean) {
    setSoftware(provider); setVersions([]); setVersion(''); setJava(''); setCatalogFailed(false); setCatalogLoading(true);
    setBusy(true); setError('');
    try {
      const [r, v] = await Promise.all([detect ? api.runtimes() : Promise.resolve(runtimes), api.versions(provider)]);
      setRuntimes(r); setVersions(v); setVersion(v[0]?.ID??'');
    } catch (err) { setCatalogFailed(true); setError(err instanceof Error ? err.message : 'Unable to load available runtimes and versions.'); }
    finally { setBusy(false); setCatalogLoading(false); }
  }
  async function openCreate() {
    setCreating(true);
    await loadVersions('vanilla',true);
  }

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    if (!selectedJava || !version) {setError('Select an available release and compatible Java runtime.');return;}
    const owner = servers.find(s => s.Port === Number(data.get('port')));
    if (owner) {
      setError(`Port ${owner.Port} is assigned to ${owner.Name}. Choose another game port.`);
      return;
    }
    setBusy(true); setError(''); setNotice(''); setTrackedJob(null);
    try {
      const job = await api.createServer({ Name: String(data.get('name')), Software: String(data.get('software')), Version: String(data.get('version')), JavaPath: String(data.get('java')), MemoryMB: Number(data.get('memory')), Port: Number(data.get('port')), EULAAccepted: data.get('eula') === 'on' });
      setTrackedJob(job.ID); setCreating(false); setNotice('Installation queued. Check the server’s status for progress.');
      await changed();
    } catch (err) { setError(err instanceof Error ? err.message : 'Unable to create server.'); }
    finally { setBusy(false); }
  }

  async function control(id: number, action: 'Start' | 'Stop' | 'Restart' | 'RetryInstall') {
    setBusy(true); setError(''); setNotice(''); setTrackedJob(null);
    try {
      const job = await api.lifecycle(id, action); setTrackedJob(job.ID);
      setNotice(`${action === 'RetryInstall' ? 'Installation retry' : action} queued.`);
      await changed();
    } catch (err) { setError(err instanceof Error ? err.message : 'Operation failed.'); }
    finally { setBusy(false); }
  }

  return <div className="card server-card">
    <div className="panel-heading"><h2>Your servers</h2><button className="quiet" disabled={busy} onClick={() => void openCreate()}>Create server</button></div>
    {error && <p className="error" role="alert">{error}</p>}
    {notice && <p role="status">{jobResult ? `${jobResult.Kind}: ${jobResult.State}${jobResult.Message ? ': '+jobResult.Message : ''}` : notice}</p>}
    {creating && <form className="create-form" onSubmit={event => void create(event)}>
      <h3>Create a Minecraft server</h3>
      {busy && <p role="status">{catalogLoading ? 'Checking verified releases and installed Java runtimes…' : 'Please wait…'}</p>}
      {!busy && versions.length===0 && <p className="muted">{catalogFailed ? "Could not verify available releases. Try again." : "No verified releases available."} <button className="quiet" type="button" onClick={()=>void loadVersions(software,true)}>Reload versions</button></p>}
      {!busy && requirement!==undefined && runtimes.length>0 && compatible.length===0 && <p className="error">This release requires Java {requirement} or newer. Install a compatible runtime or select another release.</p>}
      {!busy && !catalogFailed && runtimes.length === 0 && <p className="error">No Java runtime found. Install Java 21 or newer on the host, or configure CHUNKD_JAVA_PATHS, then reopen this form. Minecraft 26.1+ requires Java 25.</p>}
      <fieldset disabled={busy}>
        <div className="form-grid">
          <label>Server name<input name="name" required maxLength={100} placeholder="My survival world" /></label>
          <label>Server software<select name="software" value={software} onChange={e=>void loadVersions(e.target.value as 'vanilla'|'paper',false)}><option value="vanilla">Vanilla</option><option value="paper">Paper (stable builds only)</option></select></label>
          <label>Minecraft version<select name="version" required value={version} onChange={e=>{setVersion(e.target.value);setJava('');}}>{versions.map(v => <option key={v.ID}>{v.ID}</option>)}</select></label>
          <label>Java runtime<select name="java" required value={selectedJava} onChange={e=>setJava(e.target.value)}>{compatible.map(r => <option value={r.Path} key={r.Path}>Java {r.Version} — {r.Path}</option>)}</select></label>
          <label>Maximum memory (MiB)<input name="memory" type="number" min={512} max={65536} step={512} defaultValue={2048} required /></label>
          <label>Game port<input name="port" type="number" min={1024} max={65535} defaultValue={suggestedPort} required /></label>
        </div>
        <p className="muted">Release versions from 1.20.5 onward. The selected Java runtime is checked before installation and each launch. Ports and memory must also be available on this host.</p>
        <label className="checkbox"><input name="eula" type="checkbox" required /> <span>I have read and accept the <a href="https://www.minecraft.net/eula" target="_blank" rel="noreferrer">Minecraft EULA</a> for this server.</span></label>
        <div className="actions"><button type="submit" className="primary" disabled={busy || !selectedJava || !version}>Install server</button><button type="button" className="quiet" onClick={() => setCreating(false)}>Cancel</button></div>
      </fieldset>
    </form>}
    {!loaded ? <p role="status">Loading server data…</p> : servers.length === 0 ? <div className="empty"><span className="empty-block" aria-hidden="true">▧</span><h3>Your first world starts here.</h3><p>There are no Minecraft servers on this host yet.</p><p className="muted">Create a Vanilla or Paper server to get started.</p></div> : <ul className="server-list">{servers.map(s => {
      const pending = jobs.some(j => j.ServerID === s.ID && (j.State === 'Queued' || j.State === 'Running'));
      return <li key={s.ID} className="server-row">
        <div className="panel-heading"><h3><a href={`#/servers/${s.ID}`}>{s.Name}</a></h3><span className={`state state-${s.State.toLowerCase()}`}>{s.State}</span></div>
        <p>{s.Software} {s.Version}{s.Build > 0 ? ` · build ${s.Build}` : ''} · {s.MemoryMB} MiB · port <strong>{s.Port}</strong></p>
        {s.State === 'Running' && <p className="join-hint">Join with your host’s IP or hostname and port {s.Port}. Use the same Minecraft version.</p>}
        {s.LastError && <p className="error">{s.LastError}</p>}
        <div className="actions">
          <a className="quiet detail-link" href={`#/servers/${s.ID}`}>View details<span className="sr-only"> for {s.Name}</span> →</a>
          {['Stopped', 'Crashed'].includes(s.State) && <button className="quiet" disabled={busy || pending} onClick={() => void control(s.ID, 'Start')}>Start {s.Name}</button>}
          {['Running', 'Starting'].includes(s.State) && <button className="quiet" disabled={busy || pending} onClick={() => void control(s.ID, 'Stop')}>Stop {s.Name}</button>}
          {s.State === 'Running' && <button className="quiet" disabled={busy || pending} onClick={() => void control(s.ID, 'Restart')}>Restart {s.Name}</button>}
          {s.State === 'Failed' && <button className="quiet" disabled={busy || pending} onClick={() => void control(s.ID, 'RetryInstall')}>Retry installation</button>}
          {pending && <span className="muted">Operation in progress… {jobs.find(j=>j.ServerID===s.ID && j.State==='Running')?.Message}</span>}
        </div>
      </li>;
    })}</ul>}
    <section className="card" aria-label="Recent operations">
      <h2>Recent operations</h2>
      <p className="muted">Latest {jobs.length} operations; updated automatically.</p>
      {jobs.length===0 ? <p>No operations yet.</p> : <ul className="server-list">{jobs.map(j=><li key={j.ID} className="server-row">
        <div className="panel-heading"><strong>{j.Kind} · {servers.find(s=>s.ID===j.ServerID)?.Name??'Server #'+j.ServerID}</strong><span className={`state state-${j.State.toLowerCase()}`}>{j.State}</span></div>
        {j.CreatedAt && <p className="muted">{new Date(j.CreatedAt).toLocaleString()}</p>}
        {j.Message && <p className={j.State==='Failed'?'error':'muted'}>{j.Message}</p>}
      </li>)}</ul>}
    </section>
  </div>;
}
