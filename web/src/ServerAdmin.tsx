import { useState } from 'react';
import type { FormEvent } from 'react';
import { api } from './api';
import type { Server, HostConfig, JavaRuntime } from './api';

export default function ServerAdmin({ server, disabled, changed }: { server: Server; disabled: boolean; changed: () => Promise<void> }) {
  const [config, setConfig] = useState<HostConfig | null>(null);
  const [runtimes, setRuntimes] = useState<JavaRuntime[]>([]);
  const [confirming, setConfirming] = useState(false);
  const [confirmation, setConfirmation] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const editable = ['Stopped', 'Crashed', 'Failed'].includes(server.State) && !server.PID;
  const blocked = disabled || busy || !editable;
  async function edit() {
    setBusy(true);setError('');setNotice('');
    try {
      setRuntimes((await api.runtimes()).filter(r => r.Major >= server.RequiredJava));
      setConfig({ Name: server.Name, JavaPath: server.JavaPath, MemoryMB: server.MemoryMB, Port: server.Port });
    } catch (e) { setError(e instanceof Error ? e.message : 'Unable to load Java runtimes'); }
    finally { setBusy(false); }
  }
  async function save(e: FormEvent) {
    e.preventDefault(); if (!config || blocked) return;
    setBusy(true);setError('');
    try { await api.updateHostConfig(server.ID, config);setConfig(null);await changed();setNotice('Host configuration saved. Port and launch settings apply at next start or installation retry.'); }
    catch (e) { setError(e instanceof Error ? e.message : 'Unable to save configuration'); }
    finally { setBusy(false); }
  }
  async function remove(e: FormEvent) {
    e.preventDefault();if(blocked || confirmation !== server.Name) return;
    setBusy(true);setError('');
    try { await api.removeServer(server.ID, confirmation);window.location.hash = '#/'; }
    catch (e) { setError(e instanceof Error ? e.message : 'Unable to remove server'); }
    finally { setBusy(false); }
  }
  return <section className="card">
    <h2>Manage server</h2>
    {!editable && <p>Stop the server and wait for pending jobs before editing or removing it.</p>}
    {error && <p className="error" role="alert">{error}</p>}
    {notice && <p className="notice" role="status">{notice}</p>}
    {!config && <button className="quiet" disabled={blocked} onClick={() => void edit()}>Edit host configuration</button>}
    {config && <form onSubmit={e=>void save(e)}><fieldset className="settings-fields" disabled={blocked}>
      <label>Server name<input required maxLength={100} value={config.Name} onChange={e=>setConfig({...config,Name:e.target.value})}/></label>
      <label>Java runtime<select required value={config.JavaPath} onChange={e=>setConfig({...config,JavaPath:e.target.value})}>
        {!runtimes.some(r=>r.Path===config.JavaPath) && <option value={config.JavaPath}>Current runtime (not detected as compatible)</option>}
        {runtimes.map(r=><option key={r.Path} value={r.Path}>Java {r.Version} — {r.Path}</option>)}
      </select></label>
      <label>Maximum memory (MiB)<input type="number" min={512} max={65536} required value={config.MemoryMB} onChange={e=>setConfig({...config,MemoryMB:Number(e.target.value)})}/></label>
      <label>Game port<input type="number" min={1024} max={65535} required value={config.Port} onChange={e=>setConfig({...config,Port:Number(e.target.value)})}/></label>
      <div className="actions"><button className="quiet" disabled={!runtimes.some(r=>r.Path===config.JavaPath)}>Save host configuration</button><button type="button" className="quiet" onClick={()=>setConfig(null)}>Cancel</button></div>
    </fieldset></form>}
    {!confirming && <button className="quiet" disabled={blocked} onClick={()=>{setConfirming(true);setConfirmation('')}}>Remove server</button>}
    {confirming && <form onSubmit={e=>void remove(e)}><fieldset className="settings-fields" disabled={blocked}>
      <p>Remove {server.Name} from Chunkd and release its port. An installed world is moved to a private archive on the host; it is not erased and still uses disk space. Backups and job history are retained. Host access is required to recover or permanently erase archived data.</p>
      <label>Type the server name to confirm<input value={confirmation} onChange={e=>setConfirmation(e.target.value)} required autoComplete="off"/></label>
      <div className="actions"><button className="quiet" disabled={confirmation!==server.Name}>Confirm removal</button><button type="button" className="quiet" onClick={()=>setConfirming(false)}>Cancel</button></div>
    </fieldset></form>}
  </section>;
}
