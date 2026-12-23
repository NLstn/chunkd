import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import ServerPanel from './ServerPanel';
import { api } from './api';
import type { Job, Server } from './api';

vi.mock('./api', () => ({ api: { runtimes: vi.fn(), versions: vi.fn(), createServer: vi.fn(), lifecycle: vi.fn() } }));
beforeEach(() => vi.resetAllMocks());
afterEach(cleanup);

const server: Server = { ID: 1, Name: 'Survival', State: 'Stopped', CreatedAt: '', Software: 'vanilla', Version: '1.21.11', Build: 0, JavaPath: '/usr/bin/java', RequiredJava: 21, MemoryMB: 2048, Port: 25565, LastError: '', PID: 0 };
const job: Job = { ID: 1, Kind: 'Install', State: 'Queued', CreatedAt: '', ServerID: 1, Message: '' };

it('requires explicit EULA consent and queues a configured server installation', async () => {
  vi.mocked(api.runtimes).mockResolvedValue([{ Path: '/usr/bin/java', Version: '25.0.1', Major: 25 }]);
  vi.mocked(api.versions).mockResolvedValue([{ ID: '1.21.11', RequiredJava: 21 }]);
  vi.mocked(api.createServer).mockResolvedValue(job);
  const changed = vi.fn().mockResolvedValue(undefined);
  render(<ServerPanel servers={[]} jobs={[]} loaded changed={changed} />);
  const user = userEvent.setup();
  await user.click(screen.getByRole('button', { name: 'Create server' }));
  await screen.findByRole('option', { name: '1.21.11' });
  await user.type(screen.getByLabelText('Server name'), 'Survival');
  await user.click(screen.getByRole('button', { name: 'Install server' }));
  expect(api.createServer).not.toHaveBeenCalled();
  await user.click(screen.getByRole('checkbox'));
  await user.click(screen.getByRole('button', { name: 'Install server' }));
  expect(await screen.findByText(/Installation queued/)).toBeInTheDocument();
  expect(api.createServer).toHaveBeenCalledWith({ Name: 'Survival', Software: 'vanilla', Version: '1.21.11', JavaPath: '/usr/bin/java', MemoryMB: 2048, Port: 25565, EULAAccepted: true });
  expect(changed).toHaveBeenCalledOnce();
});

it('suggests a free port and identifies a conflict before installation', async () => {
  vi.mocked(api.runtimes).mockResolvedValue([{ Path: '/usr/bin/java', Version: '25', Major: 25 }]);
  vi.mocked(api.versions).mockResolvedValue([{ ID: '1.21.11', RequiredJava: 21 }]);
  render(<ServerPanel servers={[server, { ...server, ID: 2, Name: 'Creative', Port: 25566 }]} jobs={[]} loaded changed={vi.fn()} />);
  const user = userEvent.setup();
  await user.click(screen.getByRole('button', { name: 'Create server' }));
  const port = screen.getByLabelText('Game port');
  expect(port).toHaveValue(25567);
  await user.clear(port);
  await user.type(port, '25566');
  await user.type(screen.getByLabelText('Server name'), 'Third');
  await user.click(screen.getByRole('checkbox'));
  await user.click(screen.getByRole('button', { name: 'Install server' }));
  expect(screen.getByRole('alert')).toHaveTextContent('Port 25566 is assigned to Creative');
  expect(api.createServer).not.toHaveBeenCalled();
});

it('queues lifecycle actions and disables controls for a pending operation', async () => {
  vi.mocked(api.lifecycle).mockResolvedValue({ ...job, Kind: 'Start' });
  const changed = vi.fn().mockResolvedValue(undefined);
  const { rerender } = render(<ServerPanel servers={[server]} jobs={[]} loaded changed={changed} />);
  const user = userEvent.setup();
  await user.click(screen.getByRole('button', { name: 'Start Survival' }));
  expect(await screen.findByText('Start queued.')).toBeInTheDocument();
  expect(api.lifecycle).toHaveBeenCalledWith(1, 'Start');
  rerender(<ServerPanel servers={[server, { ...server, ID: 2, Name: 'Creative', Port: 25566 }]} jobs={[job]} loaded changed={changed} />);
  expect(screen.getByRole('button', { name: 'Start Survival' })).toBeDisabled();
  await user.click(screen.getByRole('button', { name: 'Start Creative' }));
  expect(api.lifecycle).toHaveBeenLastCalledWith(2, 'Start');
});

it('shows configuration guidance when no runtime is installed', async () => {
  vi.mocked(api.runtimes).mockResolvedValue([]);
  vi.mocked(api.versions).mockResolvedValue([{ ID: '1.21.11', RequiredJava: 21 }]);
  render(<ServerPanel servers={[]} jobs={[]} loaded changed={vi.fn()} />);
  await userEvent.setup().click(screen.getByRole('button', { name: 'Create server' }));
  expect(await screen.findByText(/No Java runtime found/)).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Install server' })).toBeDisabled();
});

it('selects a compatible runtime automatically and refreshes the catalogue when software changes', async () => {
  vi.mocked(api.runtimes).mockResolvedValue([{Path:'/java21',Version:'21',Major:21},{Path:'/java25',Version:'25',Major:25}]);
  vi.mocked(api.versions).mockImplementation(async software => software==='vanilla' ? [{ID:'26.4.1',RequiredJava:25},{ID:'1.21.11',RequiredJava:21}] : [{ID:'1.21.11',RequiredJava:21}]);
  render(<ServerPanel servers={[]} jobs={[]} loaded changed={vi.fn()} />);
  const user=userEvent.setup();
  await user.click(screen.getByRole('button',{name:'Create server'}));
  await screen.findByRole('option',{name:'26.4.1'});
  expect(screen.getByLabelText('Java runtime')).toHaveValue('/java25');
  await user.selectOptions(screen.getByLabelText('Minecraft version'),'1.21.11');
  expect(screen.getByLabelText('Java runtime')).toHaveValue('/java21');
  await user.selectOptions(screen.getByLabelText('Server software'),'paper');
  await screen.findByRole('option',{name:'1.21.11'});
  expect(api.versions).toHaveBeenLastCalledWith('paper');
  expect(screen.queryByRole('option',{name:'26.4.1'})).not.toBeInTheDocument();
});

it('shows actionable job history and progress', () => {
  render(<ServerPanel servers={[server]} jobs={[{...job,State:'Running',Message:'Downloading and verifying server artifact'},{...job,ID:2,State:'Failed',Message:'Download unavailable'}]} loaded changed={vi.fn()} />);
  const history=screen.getByRole('region',{name:'Recent operations'});
  expect(history).toHaveTextContent('Downloading and verifying server artifact');
  expect(history).toHaveTextContent('Download unavailable');
  expect(history).toHaveTextContent('Failed');
});

it('distinguishes upstream catalogue failure from no verified releases', async () => {
  vi.mocked(api.runtimes).mockResolvedValue([{Path:'/java25',Version:'25',Major:25}]);
  vi.mocked(api.versions).mockRejectedValueOnce(new Error('Upstream timeout')).mockResolvedValueOnce([{ID:'26.4.1',RequiredJava:25}]);
  render(<ServerPanel servers={[]} jobs={[]} loaded changed={vi.fn()} />);
  const user=userEvent.setup();
  await user.click(screen.getByRole('button',{name:'Create server'}));
  expect(await screen.findByText(/Could not verify available releases/)).toBeInTheDocument();
  expect(screen.queryByText(/No verified releases available/)).not.toBeInTheDocument();
  expect(screen.getByRole('button',{name:'Install server'})).toBeDisabled();
  await user.click(screen.getByRole('button',{name:'Reload versions'}));
  await screen.findByRole('option',{name:'26.4.1'});
  expect(screen.getByRole('button',{name:'Install server'})).toBeEnabled();
});
