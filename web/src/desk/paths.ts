/** Whether an address belongs to the portal of the service desk. */
export function isPortalPath(pathname: string): boolean {
  return pathname === "/portal" || pathname.startsWith("/portal/");
}
