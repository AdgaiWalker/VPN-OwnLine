// Inject faults only into an isolated mock pipe. Never forward a write request.
import { spawn } from 'node:child_process';
import { writeFileSync } from 'node:fs';
import { createInterface } from 'node:readline';

const child = spawn(process.argv[2], ['mcp', '--mock'], { stdio: ['pipe', 'pipe', 'ignore'] });
child.stdout.pipe(process.stdout);
child.on('exit', () => process.exit(0));
child.stdin.on('error', () => process.exit(1));
const input = createInterface({ input: process.stdin });
input.on('close', () => child.stdin.end());
input.on('line', line => {
  const req = JSON.parse(line);
  if (req.method === 'tools/call') {
    switch (req.params.name) {
      case 'logs':
      case 'status':
        // The test waits for this marker before asking the host to cancel.
        writeFileSync(process.argv[3] + '.' + req.params.name, 'received');
        return;
      case 'plan_intent':
        writeFileSync(process.argv[3] + '.dropped', 'disconnected');
        child.stdin.end();
        return;
      case 'doctor':
        writeFileSync(process.argv[3] + '.generation', String(process.pid));
        break;
      default:
        process.exit(1);
    }
  }
  child.stdin.write(line + '\n');
});
