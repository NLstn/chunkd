import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import ServerDetails from './ServerDetails';
import { api, ApiError } from './api';

vi.mock('./api', async importOriginal => ({ ...await importOriginal<typeof import('./api')>(), api: { server: vi.fn(), details: vi.fn(), settings: vi.fn(), command: vi.fn(), saveSettings: vi.fn(), lifecycle: vi.fn(), recheck: vi.fn(), runtimes: vi.fn(), updateHostConfig: vi.fn(), removeServer: vi.fn() } }));
const server = { ID: 1, Name: 'Survival', State: 'Stopped', CreatedAt: '', Software: 'vanilla', Version: '1.21.11', Build: 0, JavaPath: '/usr/bin/java', RequiredJava: 21, MemoryMB: 2048, Port: 25565, LastError: '', PID: 0 };
const settings = { MOTD: 'My world', MaxPlayers: 20, Difficulty: 'easy', GameMode: 'survival', ViewDistance: 10, PVP: true, WhiteList: false };
beforeEach(() => {
 vi.resetAllMocks();
 vi.mocked(api.server).mockResolvedValue(server);
 vi.mocked(api.details).mockResolvedValue({ CPUPercent: null, MemoryMB: null, UptimeSeconds: null, Players: null, Logs: '', LogOffset: 0, LogReset: false });
 vi.mocked(api.settings).mockResolvedValue(settings);
});
afterEach(cleanup);

it('shows unavailable metrics instead of invented zeroes for stopped servers', async () => {
 render(<ServerDetails id={1} tab="overview" />);
 expect(await screen.findByRole('heading', { name: 'Survival' })).toBeInTheDocument();
 expect(screen.getAllByText('Unavailable')).toHaveLength(4);
 expect(screen.getByRole('link', { name: /All servers/ })).toHaveAttribute('href', '#/');
});
it.each([0, 7])('shows a reported player count of %i', async Players => {
 vi.mocked(api.server).mockResolvedValue({ ...server, State: 'Running', PID: 123 });
 vi.mocked(api.details).mockResolvedValue({ CPUPercent: null, MemoryMB: null, UptimeSeconds: 30, Players, Logs: '', LogOffset: 0, LogReset: false });
 render(<ServerDetails id={1} tab="overview" />);
 expect((await screen.findByText('Players online')).nextElementSibling).toHaveTextContent(String(Players));
});
it('sends console commands for the selected running server', async () => {
 vi.mocked(api.server).mockResolvedValue({ ...server, State: 'Running', PID: 123 });
 vi.mocked(api.command).mockResolvedValue();
 render(<ServerDetails id={1} tab="console" />);
 const input = await screen.findByLabelText('Console command');
 await userEvent.type(input, 'say hello');
 await userEvent.click(screen.getByRole('button', { name: 'Send command' }));
 expect(api.command).toHaveBeenCalledWith(1, 'say hello');
 expect(await screen.findByText(/Command sent/)).toBeInTheDocument();
 expect(input).toHaveValue('');
});
it('saves validated settings and explains when changes apply', async () => {
 vi.mocked(api.saveSettings).mockResolvedValue();
 render(<ServerDetails id={1} tab="settings" />);
 const motd = await screen.findByLabelText('Server message (MOTD)');
 await userEvent.clear(motd); await userEvent.type(motd, 'New world');
 await userEvent.click(screen.getByRole('button', { name: 'Save settings' }));
 expect(api.saveSettings).toHaveBeenCalledWith(1, { ...settings, MOTD: 'New world' });
 expect(await screen.findByText(/Settings saved/)).toBeInTheDocument();
});
it('prevents settings edits while running', async () => {
 vi.mocked(api.server).mockResolvedValue({ ...server, State: 'Running' });
 render(<ServerDetails id={1} tab="settings" />);
 expect(await screen.findByLabelText('Server message (MOTD)')).toBeDisabled();
 expect(screen.getByRole('button', { name: 'Save settings' })).toBeDisabled();
});
it('keeps launches blocked until a lock recheck succeeds', async () => {
 vi.mocked(api.server).mockResolvedValueOnce({ ...server, State: 'Unknown', PID: 321 });
 vi.mocked(api.recheck).mockRejectedValueOnce(new ApiError(409, 'Still locked')).mockResolvedValueOnce();
 render(<ServerDetails id={1} tab="overview" />);
 const check = await screen.findByRole('button', { name: 'Recheck server lock' });
 expect(screen.getByText(/Last recorded PID/)).toBeInTheDocument();
 await userEvent.click(check);
 expect(await screen.findByRole('alert')).toHaveTextContent('Still locked');
 expect(screen.queryByRole('button', { name: 'Start server' })).toBeNull();
 await userEvent.click(check);
 expect(api.recheck).toHaveBeenCalledWith(1);
 expect(await screen.findByRole('button', { name: 'Start server' })).toBeEnabled();
 expect(api.lifecycle).not.toHaveBeenCalled();
});
it('handles a missing server', async () => {
 vi.mocked(api.server).mockRejectedValue(new ApiError(404, 'Server not found'));
 render(<ServerDetails id={100} tab="overview" />);
 expect(await screen.findByRole('heading', { name: 'Server not found' })).toBeInTheDocument();
});

it('saves stopped server host configuration', async () => {
 vi.mocked(api.runtimes).mockResolvedValue([{Path: '/usr/bin/java', Version:'21', Major:21}]);
 vi.mocked(api.updateHostConfig).mockResolvedValue();
 render(<ServerDetails id={1} tab="overview" />);
 await userEvent.click(await screen.findByRole('button',{name:'Edit host configuration'}));
 const name=await screen.findByLabelText('Server name');
 await userEvent.clear(name);await userEvent.type(name,'Renamed');
 await userEvent.click(screen.getByRole('button',{name:'Save host configuration'}));
 expect(api.updateHostConfig).toHaveBeenCalledWith(1,{Name:'Renamed',JavaPath:'/usr/bin/java',MemoryMB:2048,Port:25565});
});
it('requires explicit name confirmation to remove a world', async () => {
 vi.mocked(api.removeServer).mockResolvedValue();
 render(<ServerDetails id={1} tab="overview" />);
 await userEvent.click(await screen.findByRole('button',{name:'Remove server'}));
 const confirm=screen.getByRole('button',{name:'Confirm removal'});
 expect(confirm).toBeDisabled();
 await userEvent.type(screen.getByLabelText('Type the server name to confirm'),'Survival');
 await userEvent.click(confirm);
 expect(api.removeServer).toHaveBeenCalledWith(1,'Survival');
});
