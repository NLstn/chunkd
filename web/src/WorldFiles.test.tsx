import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, render,screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import WorldFiles from './WorldFiles';

afterEach(() => {cleanup();vi.unstubAllGlobals();vi.restoreAllMocks();});
it('lists a folder and browses its contents using the authenticated bound actions', async () => {
 const fetchMock=vi.fn(async (_url:string, init:RequestInit) => {
  const request=JSON.parse(String(init.body));
  const value=request.Path===''?[{Name:'world',Directory:true,Size:0,Managed:false}]:[{Name:'level.dat',Directory:false,Size:100,Managed:false}];
  return {ok:true,status:200,json:async()=>({value})};
 });
 vi.stubGlobal('fetch',fetchMock);
 render(<WorldFiles id={1} state="Stopped" backups={false}/>);
 expect(await screen.findByText('world')).toBeInTheDocument();
 await userEvent.click(screen.getByRole('button',{name:'Open'}));
 expect(await screen.findByText('level.dat')).toBeInTheDocument();
 expect(fetchMock).toHaveBeenLastCalledWith('/odata/Servers(1)/Chunkd.ListWorld',expect.objectContaining({body:'{"Path":"world"}',credentials:'same-origin'}));
});
it('requires confirmation before restoring an existing backup',async()=>{
 const fetchMock=vi.fn(async (url:string) => {
  if(url.endsWith('ListBackups'))return {ok:true,status:200,json:async()=>({value:[{Name:'fixture.zip',Size:100,CreatedAt:'2026-01-01T00:00:00Z'}]})};
  if(url.endsWith('RestoreBackup'))return {ok:true,status:202,json:async()=>({ID:5})};
  return {ok:true,status:200,json:async()=>({ID:5,State:'Succeeded'})};
 });
 vi.stubGlobal('fetch',fetchMock);const confirm=vi.spyOn(window,'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true);
 render(<WorldFiles id={2} state="Stopped" backups={true}/>);
 const restore=await screen.findByRole('button',{name:'Restore'});
 await userEvent.click(restore);expect(fetchMock).toHaveBeenCalledTimes(1);expect(confirm).toHaveBeenCalled();
 await userEvent.click(restore);
 expect(await screen.findByText('World restored.')).toBeInTheDocument();
 expect(fetchMock).toHaveBeenCalledWith('/odata/Servers(2)/Chunkd.RestoreBackup',expect.objectContaining({body:'{"Name":"fixture.zip","Confirm":"fixture.zip"}'}));
});
it('does not offer file actions on a running server',()=>{
 const fetchMock=vi.fn();vi.stubGlobal('fetch',fetchMock);
 render(<WorldFiles id={1} state="Running" backups={false}/>);
 expect(screen.getByText(/Stop the server/)).toBeInTheDocument();
 expect(screen.queryByLabelText('Upload file')).toBeNull();expect(fetchMock).not.toHaveBeenCalled();
});
it('confirms explicitly before permanently removing a regular file',async()=>{
 const fetchMock=vi.fn(async (url:string) => {
  if(url.endsWith('RemoveWorld')) return {ok:true,status:204};
  return {ok:true,status:200,json:async()=>({value:[{Name:'fixture.txt',Directory:false,Size:100,Managed:false}]})};
 });
 vi.stubGlobal('fetch',fetchMock);vi.spyOn(window,'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true);
 render(<WorldFiles id={1} state="Stopped" backups={false}/>);
 const remove=await screen.findByRole('button',{name:'Remove file'});
 await userEvent.click(remove);expect(fetchMock).toHaveBeenCalledTimes(1);
 await userEvent.click(remove);
 expect(await screen.findByText('File removed.')).toBeInTheDocument();
 expect(fetchMock).toHaveBeenCalledWith('/odata/Servers(1)/Chunkd.RemoveWorld',expect.objectContaining({body:'{"Path":"fixture.txt","Confirm":"fixture.txt"}'}));
});
