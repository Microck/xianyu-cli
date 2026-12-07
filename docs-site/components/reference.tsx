import reference from '@/lib/reference.json';

interface Flag {
  flag: string;
  short: string;
  type: string;
  description: string;
  default: string;
}

interface Command {
  path: string;
  usage: string;
  flags: Flag[];
}

const commands = reference as Record<string, Command>;

/**
 * One generated flag table. The rows come from `lib/reference.json`, which is
 * read from the binary's own --help output, so a flag documented here is a flag
 * the CLI has. The prose around the table is written by hand.
 */
export function Flags({ command }: { command: string }) {
  const entry = commands[command];

  if (!entry) {
    throw new Error(`reference.json has no command "${command}". Add it to scripts/gen-reference.mjs.`);
  }
  if (entry.flags.length === 0) {
    return (
      <p>
        <code>xianyu {entry.path}</code> takes no flags of its own.
      </p>
    );
  }

  return (
    <table>
      <thead>
        <tr>
          <th>Flag</th>
          <th>Type</th>
          <th>Default</th>
          <th>Description</th>
        </tr>
      </thead>
      <tbody>
        {entry.flags.map((flag) => (
          <tr key={flag.flag}>
            <td>
              <code>{flag.short ? `${flag.short}, ${flag.flag}` : flag.flag}</code>
            </td>
            <td>{flag.type ? <code>{flag.type}</code> : 'boolean'}</td>
            <td>{flag.default ? <code>{flag.default}</code> : '\u2013'}</td>
            <td>{flag.description}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

/** The command's own synopsis, straight from the binary. */
export function Usage({ command }: { command: string }) {
  const entry = commands[command];

  if (!entry) {
    throw new Error(`reference.json has no command "${command}". Add it to scripts/gen-reference.mjs.`);
  }

  return (
    <pre>
      <code>{entry.usage}</code>
    </pre>
  );
}
