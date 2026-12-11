// shouldReload is true when the server runs another build than the page
// loaded, unless the page already reloaded once for that build.
export function shouldReload(loadedCommit: string, serverCommit: string, reloadedFor: string | null): boolean {
  return loadedCommit !== "" && serverCommit !== "" && loadedCommit !== serverCommit && reloadedFor !== serverCommit
}
