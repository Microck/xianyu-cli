import type { BaseLayoutProps } from 'fumadocs-ui/layouts/shared';

/*
 * Two logo files, swapped by the theme class rather than by prefers-color-scheme:
 * the site sets `.dark` on <html> and the nav toggle flips it, so a media query
 * would show the wrong wordmark after a manual switch.
 */
export const baseOptions: BaseLayoutProps = {
  nav: {
    title: (
      <span className="inline-flex items-center gap-2 font-semibold">
        <img
          src="/xianyu-cli-logo-light.svg"
          alt="xianyu-cli"
          width={1177}
          height={345}
          className="h-8 w-auto dark:hidden"
        />
        <img
          src="/xianyu-cli-logo-dark.svg"
          alt=""
          aria-hidden="true"
          width={1177}
          height={345}
          className="hidden h-8 w-auto dark:block"
        />
      </span>
    ),
  },
  githubUrl: 'https://github.com/Microck/xianyu-cli',
};
