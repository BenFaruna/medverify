// The landing page is public and works without JavaScript. When a session
// already exists, the signed-out invitations are replaced so a returning
// visitor is not asked to sign in again. A failed check changes nothing: the
// served page is still correct for someone who is signed out.

async function applySession() {
  let response;
  try {
    response = await fetch("/v1/account", {
      headers: { Accept: "application/json" },
      credentials: "same-origin",
    });
  } catch {
    // Offline or a blocked request: keep the signed-out page.
    return;
  }

  if (!response.ok) return;

  for (const link of document.querySelectorAll("[data-signed-in-label]")) {
    link.textContent = link.dataset.signedInLabel;
    if (link.dataset.signedInHref) link.href = link.dataset.signedInHref;
  }

  for (const node of document.querySelectorAll("[data-signed-out-only]")) {
    node.hidden = true;
  }

  // The primary header action becomes "Open chats", so the separate sign-in
  // link (and the duplicate footer link) would only repeat the same route.
  for (const node of document.querySelectorAll("[data-signed-in-hide]")) {
    node.hidden = true;
  }

  document.documentElement.dataset.session = "signed-in";
}

void applySession();
