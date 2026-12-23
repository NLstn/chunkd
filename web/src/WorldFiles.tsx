import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';

interface Entry { Name: string; Directory: boolean; Size: number; Managed: boolean }
interface Chunk { Data: string; Total: number; Modified: string }
interface Backup { Name: string; Size: number; CreatedAt: string }
interface Job { ID: number; State: string; Message: string }
const chunkSize = 256 * 1024;
const fileLimit = 64 * 1024 * 1024;

async function action<T>(id: number, name: string, parameters: Record<string, unknown> = {}): Promise<T> {
  const response = await fetch(`/odata/Servers(${id})/Chunkd.${name}`, {
    method: 'POST', credentials: 'same-origin',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', 'X-Chunkd-Request': '1' },
    body: JSON.stringify(parameters),
  });
  if (!response.ok) {
    const error = await response.json().catch(() => null);
    throw new Error(error?.error?.message ?? `Request failed (${response.status})`);
  }
  if (response.status === 204) return undefined as T;
  return response.json() as Promise<T>;
}
function encode(bytes: Uint8Array) {
  let binary = '';
  for (let i = 0; i < bytes.length; i += 8192) binary += String.fromCharCode(...bytes.subarray(i, i + 8192));
  return btoa(binary);
}
async function read(id: number, operation: string, parameters: Record<string, unknown>, report: (s: string) => void, limit: number) {
  const parts: BlobPart[] = [];
  let offset = 0, total = -1; let modified = "";
  do {
    const {value} = await action<{value: Chunk}>(id, operation, {...parameters, Offset: offset});
    if (total === -1) {total = value.Total; modified = value.Modified;}
    if (value.Total !== total || value.Modified !== modified || total < 0 || total > limit) throw new Error('File changed or exceeds the download limit.');
    const bytes = Uint8Array.from(atob(value.Data), c => c.charCodeAt(0));
    if (bytes.length > chunkSize || offset + bytes.length > total || (!bytes.length && offset < total)) throw new Error('Incomplete file transfer.');
    parts.push(bytes.buffer as ArrayBuffer);
    offset += bytes.length;
    report(`Read ${offset} / ${total} bytes`);
  } while (offset < total);
  return {blob:new Blob(parts),modified};
}
async function upload(id: number, path: string, file: Blob, replace: boolean, expectedModified: string, report: (s: string) => void) {
  if (file.size > fileLimit) throw new Error('File exceeds the 64 MiB limit.');
  const token = crypto.randomUUID();
  let offset = 0;
  do {
    const bytes = new Uint8Array(await file.slice(offset, offset + chunkSize).arrayBuffer());
    await action<void>(id, 'UploadWorld', {Path: path, Token: token, Offset: offset, Total: file.size, Data: encode(bytes), Replace: replace, ExpectedModified: expectedModified});
    offset += bytes.length;
    report(`Uploaded ${offset} / ${file.size} bytes`);
  } while (offset < file.size);
}
function download(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url; a.download = filename; a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
function size(bytes: number) { return bytes >= 1024 * 1024 ? `${(bytes / (1024 * 1024)).toFixed(1)} MiB` : `${Math.ceil(bytes / 1024)} KiB`; }

export default function WorldFiles({id, state, backups}: {id: number; state: string; backups: boolean}) {
  const [dir, setDir] = useState('');
  const [entries, setEntries] = useState<Entry[]>([]);
  const [archives, setArchives] = useState<Backup[]>([]);
  const [editor, setEditor] = useState<{path: string; text: string; modified: string} | null>(null);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const stopped = state === 'Stopped';
  const full = (name: string) => dir ? `${dir}/${name}` : name;

  async function refresh() {
    if (backups) setArchives((await action<{value: Backup[]}>(id, 'ListBackups')).value);
    else if (stopped) setEntries((await action<{value: Entry[]}>(id, 'ListWorld', {Path: dir})).value);
  }
  useEffect(() => {
    let active = true;
    setError(''); setNotice(''); setEditor(null); setEntries([]);
    if (backups || stopped) {
      const promise = backups ? action<{value: Backup[]}>(id, 'ListBackups').then(r => {if (active) setArchives(r.value);}) :
        action<{value: Entry[]}>(id, 'ListWorld', {Path: dir}).then(r => {if (active) setEntries(r.value);});
      void promise.catch(e => {if (active) setError(e.message);});
    }
    return () => {active = false;};
  }, [id, dir, stopped, backups]);

  async function run(work: () => Promise<void>) {
    setBusy(true); setError(''); setNotice('');
    try { await work(); }
    catch (e) {setError(e instanceof Error ? e.message : 'Operation failed');}
    finally {setBusy(false);}
  }
  async function waitJob(job: Job) {
    for (let i = 0; i < 480; i++) {
      const response = await fetch(`/odata/Jobs(${job.ID})`, {credentials: 'same-origin'});
      if (!response.ok) throw new Error('Cannot read job status.');
      const current: Job = await response.json();
      if (current.State === 'Succeeded') return;
      if (current.State === 'Failed') throw new Error(current.Message || 'Job failed.');
      setNotice(`Job ${job.ID}: ${current.State}`);
      await new Promise(resolve => setTimeout(resolve, 1000));
    }
    throw new Error('Still running. Refresh the backup list later.');
  }
  function mkdir(e: FormEvent<HTMLFormElement>) {
    e.preventDefault(); const form = e.currentTarget; const name = String(new FormData(form).get('name'));
    if (!name || name.includes('/') || name.includes('\\')) {setError('Enter one directory name.');return;}
    void run(async () => {await action(id, 'MakeWorldDir', {Path: full(name)});form.reset();await refresh();});
  }

  return <section className="card">
    <div className="panel-heading"><h2>{backups ? 'World backups' : 'Server files'}</h2><button className="quiet" disabled={busy || (!backups && !stopped)} onClick={() => void run(refresh)}>Refresh</button></div>
    {!stopped && <p className="muted">Stop the server to {backups ? 'create or restore backups' : 'browse and edit its files'}.</p>}
    {error && <p className="error" role="alert">{error}</p>}
    {notice && <p role="status">{notice}</p>}
    {backups ? <>
      <p>This is a world/plugin backup, not full disaster recovery. Server configuration (including server.properties), runtime, server JAR and EULA are not backed up or restored. Limit: 256 MiB compressed / 2 GiB unpacked. Restore requires a stopped server and retains the displaced world for host recovery.</p>
      <button className="primary" disabled={!stopped || busy} onClick={() => void run(async () => {await waitJob(await action<Job>(id, 'CreateBackup'));await refresh();setNotice('Backup completed.');})}>Create backup</button>
      {archives.length === 0 ? <p>No backups yet.</p> : <ul className="items">{archives.map(a => <li key={a.Name}>
        <div><strong>{new Date(a.CreatedAt).toLocaleString()}</strong><p>{size(a.Size)} · {a.Name}</p></div>
        <div className="actions"><button className="quiet" disabled={busy} onClick={() => void run(async () => {download((await read(id, 'ReadBackup', {Name: a.Name}, setNotice, 256 * 1024 * 1024)).blob, a.Name);setNotice('Backup downloaded.');})}>Download</button>
          <button className="quiet" disabled={!stopped || busy} onClick={() => {if (window.confirm('Replace the current world with this backup? The displaced world is retained on the host.')) void run(async () => {await waitJob(await action<Job>(id, 'RestoreBackup', {Name:a.Name,Confirm:a.Name}));setNotice('World restored.');});}}>Restore</button>
        </div></li>)}</ul>}
    </> : stopped && <>
      <p className="muted">Files up to 64 MiB; text editor up to 1 MiB. Managed files are read-only here.</p>
      <p>Directory: /{dir}</p>
      <div className="actions">
        <button className="quiet" disabled={!dir || busy} onClick={() => setDir(dir.split('/').slice(0,-1).join('/'))}>Up one folder</button>
        <label>Upload file<input type="file" disabled={busy} onChange={event => {
          const file=event.target.files?.[0];event.target.value='';
          if (file) void run(async () => {await upload(id, full(file.name), file, false, '', setNotice);await refresh();setNotice('Upload complete.');});
        }}/></label>
        <form className="actions" onSubmit={mkdir}><label>New folder<input name="name" disabled={busy} required/></label><button className="quiet" disabled={busy}>Create folder</button></form>
      </div>
      {entries.length === 0 ? <p>No files in this folder.</p> : <ul className="items">{entries.map(e => <li key={e.Name}>
        <div><strong>{e.Name}</strong><p>{e.Directory?'Folder':size(e.Size)}{e.Managed?' · Managed by Chunkd':''}</p></div>
        <div className="actions">{e.Directory ? <button className="quiet" disabled={busy} onClick={() => setDir(full(e.Name))}>Open</button> : <>
          <button className="quiet" disabled={busy || e.Size>fileLimit} onClick={() => void run(async () => {download((await read(id,'ReadWorld',{Path:full(e.Name)},setNotice,fileLimit)).blob,e.Name);setNotice('Download complete.');})}>Download</button>
          <button className="quiet" disabled={busy || e.Managed || e.Size>1024*1024} onClick={() => void run(async () => {const {blob,modified}=await read(id,'ReadWorld',{Path:full(e.Name)},setNotice,1024*1024);const text=new TextDecoder('utf-8',{fatal:true}).decode(await blob.arrayBuffer());if(text.includes('\0'))throw new Error('Not a text file.');setEditor({path:full(e.Name),text,modified});setNotice('');})}>Edit text</button>
          <button className="quiet" disabled={busy || e.Managed} onClick={() => {
           const name=window.prompt('Rename file (same folder)',e.Name);
           if(name===null||name===e.Name)return;
           if(!name||name.includes('/')||name.includes('\\')){setError('Enter one filename.');return;}
           void run(async()=>{await action(id,'RenameWorld',{Path:full(e.Name),NewPath:full(name)});await refresh();setNotice('File renamed.');});
          }}>Rename</button>
          <button className="quiet" disabled={busy || e.Managed} onClick={() => {
            if(window.confirm(`Permanently remove ${full(e.Name)}? Create a backup first if you need to keep it.`))void run(async()=>{await action(id,'RemoveWorld',{Path:full(e.Name),Confirm:full(e.Name)});await refresh();setNotice('File removed.');});
          }}>Remove file</button>
        </>}</div>
      </li>)}</ul>}
      {editor && <form onSubmit={event => {event.preventDefault();void run(async () => {const blob=new Blob([editor.text]);if(blob.size>1024*1024)throw new Error('Text editor limit is 1 MiB.');await upload(id,editor.path,blob,true,editor.modified,setNotice);setEditor(null);await refresh();setNotice('File saved.');});}}>
        <label>Editing {editor.path}<textarea rows={16} style={{width:'100%'}} disabled={busy} value={editor.text} onChange={e => setEditor({...editor,text:e.target.value})}/></label>
        <div className="actions"><button className="quiet" disabled={busy}>Save file</button><button type="button" className="quiet" disabled={busy} onClick={() => setEditor(null)}>Cancel</button></div>
      </form>}
    </>}
  </section>;
}
