import { createContext, useContext, type ComponentProps } from 'react';

export const ViewingGroup = createContext('');

// Put the scope in the real href so copying a link or opening a new tab
// keeps exactly the same view as ordinary in-app navigation.
export function WorkspaceLink({href,...props}:ComponentProps<'a'>) {
  const group = useContext(ViewingGroup);
  if (group && href) {
    const dest = new URL(href, window.location.origin);
    if (dest.origin===window.location.origin) {
      dest.searchParams.set('group',group);
      href=dest.pathname+dest.search+dest.hash;
    }
  }
  return <a {...props} href={href}/>;
}
