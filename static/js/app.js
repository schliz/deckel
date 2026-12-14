// Deckel client behaviour. No inline scripts or handlers anywhere in the
// templates (CSP: script-src 'self'); everything is wired here through event
// delegation and data-* attributes. Plain browser JS, no build step.
(function () {
  'use strict';

  var doc = document;

  function $(selector, root) { return (root || doc).querySelector(selector); }
  function $all(selector, root) { return Array.prototype.slice.call((root || doc).querySelectorAll(selector)); }

  // ---------------------------------------------------------------- money

  // Mirrors the server's formatCents: "1,50 €" with a no-break space, "-1,50 €".
  function formatCents(cents) {
    var negative = cents < 0;
    var abs = Math.abs(cents);
    var euros = Math.floor(abs / 100);
    var rest = abs % 100;
    return (negative ? '-' : '') + euros + ',' + (rest < 10 ? '0' : '') + rest + ' €';
  }

  // ---------------------------------------------------------------- CSRF

  function csrfToken() {
    var meta = $('meta[name="csrf-token"]');
    return meta ? meta.getAttribute('content') : '';
  }

  doc.addEventListener('htmx:configRequest', function (evt) {
    evt.detail.headers['X-CSRF-Token'] = csrfToken();
  });

  // ---------------------------------------------------------------- theme

  function syncThemeButton() {
    var button = $('[data-action="toggle-theme"]');
    if (button) {
      button.setAttribute('aria-pressed', String(doc.documentElement.getAttribute('data-theme') === 'business2'));
    }
  }

  function toggleTheme() {
    var next = doc.documentElement.getAttribute('data-theme') === 'business2' ? 'corporate2' : 'business2';
    doc.documentElement.setAttribute('data-theme', next);
    try { localStorage.setItem('theme', next); } catch (e) { /* storage blocked */ }
    syncThemeButton();
  }

  // ---------------------------------------------------------------- toasts

  var TOAST_MS = 4000;
  var TOAST_ERROR_MS = 8000;

  function toastZone() { return doc.getElementById('toast-zone'); }

  // The toast zone lives in the top layer (popover) so it stays visible above
  // an open modal <dialog>. Re-showing it moves it back to the top of the stack.
  function promoteToastZone() {
    var zone = toastZone();
    if (!zone || typeof zone.showPopover !== 'function') return;
    try {
      if (zone.matches(':popover-open')) zone.hidePopover();
      zone.showPopover();
    } catch (e) { /* popover unsupported or detached */ }
  }

  function dismissToast(el) {
    if (!el.parentNode || el.classList.contains('toast-exit')) return;
    el.classList.add('toast-exit');
    el.addEventListener('animationend', function () { el.remove(); }, { once: true });
    setTimeout(function () { el.remove(); }, 600); // reduced motion: no animationend
  }

  function armToast(el) {
    var remaining = el.classList.contains('alert-error') ? TOAST_ERROR_MS : TOAST_MS;
    var started = 0;
    var timer = null;

    function run() {
      clearTimeout(timer);
      started = Date.now();
      timer = setTimeout(function () { dismissToast(el); }, Math.max(remaining, 1000));
    }
    function pause() {
      clearTimeout(timer);
      remaining -= Date.now() - started;
    }

    el.addEventListener('mouseenter', pause);
    el.addEventListener('mouseleave', run);
    el.addEventListener('focusin', pause);
    el.addEventListener('focusout', run);
    el.addEventListener('click', function () { dismissToast(el); });
    run();
  }

  function showToast(type, message) {
    var zone = toastZone();
    if (!zone) return;
    var el = doc.createElement('div');
    el.className = 'alert alert-' + type + ' toast-item shadow-lg';
    if (type === 'error') el.setAttribute('role', 'alert');
    var span = doc.createElement('span');
    span.textContent = message;
    el.appendChild(span);
    zone.appendChild(el); // the observer below arms the timer
  }

  function observeToasts() {
    var zone = toastZone();
    if (!zone) return;
    $all('.toast-item', zone).forEach(armToast);
    new MutationObserver(function (records) {
      records.forEach(function (record) {
        Array.prototype.forEach.call(record.addedNodes, function (node) {
          if (node.nodeType === 1 && node.classList.contains('toast-item')) armToast(node);
        });
      });
    }).observe(zone, { childList: true });
    promoteToastZone();
  }

  // Network failures never reach the server's error toast.
  var NETWORK_ERROR = 'Verbindung fehlgeschlagen. Bitte Seite neu laden und erneut versuchen.';
  doc.addEventListener('htmx:sendError', function () { showToast('error', NETWORK_ERROR); });
  doc.addEventListener('htmx:timeout', function () { showToast('error', 'Zeitüberschreitung. Bitte erneut versuchen.'); });

  // Error responses are swapped (see htmx-config) so the OOB toast is processed;
  // the server sends HX-Reswap: none to keep the target untouched. Guard against
  // error pages that do not come from the app (proxy, gateway): never swap those.
  doc.addEventListener('htmx:beforeSwap', function (evt) {
    var detail = evt.detail;
    if (!detail.isError || !detail.xhr) return;
    var body = detail.serverResponse || '';
    if (body.indexOf('toast-zone') !== -1) {
      if (!detail.xhr.getResponseHeader('HX-Reswap')) detail.swapOverride = 'none';
      return;
    }
    detail.shouldSwap = false;
    var status = detail.xhr.status;
    showToast('error', status >= 500
      ? 'Serverfehler. Bitte später erneut versuchen.'
      : status === 403
        ? 'Zugriff verweigert oder Sitzung abgelaufen. Bitte Seite neu laden.'
        : 'Die Anfrage konnte nicht ausgeführt werden.');
  });

  // ---------------------------------------------------------------- modal

  function modalHost() { return doc.getElementById('modal'); }

  // Input modality on <html data-input="keyboard|pointer">. Focus rings are
  // only drawn for keyboard use (CSS), and dialogs opened by touch or mouse
  // focus themselves instead of their first button: iOS Safari otherwise
  // rings the first button of every dialog after a tap.
  function setInputModality(kind) {
    if (doc.documentElement.getAttribute('data-input') !== kind) {
      doc.documentElement.setAttribute('data-input', kind);
    }
  }
  doc.addEventListener('keydown', function (evt) {
    if (evt.metaKey || evt.ctrlKey || evt.altKey) return;
    setInputModality('keyboard');
  }, true);
  doc.addEventListener('pointerdown', function () { setInputModality('pointer'); }, true);
  function usingKeyboard() { return doc.documentElement.getAttribute('data-input') === 'keyboard'; }

  function openPendingModal() {
    var host = modalHost();
    if (!host) return;
    var dialog = $('dialog', host);
    if (!dialog || dialog.open) return;
    try {
      dialog.showModal();
    } catch (e) {
      return;
    }
    if (!usingKeyboard()) {
      dialog.setAttribute('tabindex', '-1');
      dialog.focus({ preventScroll: true });
    }
    // Compatibility hook: DaisyUI treats .modal-open like [open]; selectors in
    // tests and styles can rely on it.
    dialog.classList.add('modal-open');
    promoteToastZone();
    var url = dialog.getAttribute('data-redirect-url');
    if (url) {
      var delay = parseInt(dialog.getAttribute('data-redirect-delay'), 10) || 3000;
      setTimeout(function () { window.location.href = url; }, delay);
    }
  }

  function closeModal() {
    var dialog = $('#modal dialog[open]');
    if (dialog) dialog.close();
  }

  doc.addEventListener('htmx:afterSwap', openPendingModal);
  doc.addEventListener('htmx:oobAfterSwap', openPendingModal);

  // "close" does not bubble: use a capturing listener.
  doc.addEventListener('close', function (evt) {
    var dialog = evt.target;
    var host = modalHost();
    if (!host || !(dialog instanceof HTMLDialogElement) || !host.contains(dialog)) return;
    var url = dialog.getAttribute('data-redirect-url');
    host.replaceChildren();
    if (url) window.location.href = url;
  }, true);

  doc.addEventListener('deckel:closeModal', closeModal);

  // Fallback for confirm/edit dialogs: close after a successful request even if
  // the server did not send deckel:closeModal.
  doc.addEventListener('htmx:afterRequest', function (evt) {
    var elt = evt.detail && evt.detail.elt;
    if (evt.detail && evt.detail.successful && elt && elt.hasAttribute && elt.hasAttribute('data-close-on-success')) {
      closeModal();
    }
  });

  // ---------------------------------------------------------------- quantity stepper

  function parseIntAttr(root, name, fallback) {
    var value = parseInt(root.getAttribute(name), 10);
    return isNaN(value) ? fallback : value;
  }

  function changeQty(root, delta) {
    var input = $('[data-qty-input]', root);
    if (!input) return;
    var max = parseIntAttr(root, 'data-max-qty', 1);
    var qty = Math.max(1, Math.min(max, (parseInt(input.value, 10) || 1) + delta));
    input.value = qty;

    var total = parseIntAttr(root, 'data-unit-price', 0) * qty;
    var totalEl = $('[data-qty-total]', root);
    if (totalEl) totalEl.textContent = formatCents(total);
    var displayEl = $('[data-qty-display]', root);
    if (displayEl) displayEl.textContent = String(qty);

    var minus = $('[data-qty-step="-1"]', root);
    var plus = $('[data-qty-step="1"]', root);
    if (minus) minus.disabled = qty <= 1;
    if (plus) plus.disabled = qty >= max;

    if (root.hasAttribute('data-balance')) {
      var balance = parseIntAttr(root, 'data-balance', 0);
      var projected = $('[data-qty-projected]', root);
      if (projected) projected.textContent = formatCents(balance - total);
      var submit = $('[data-qty-submit]', root);
      if (submit) {
        var limited = root.getAttribute('data-hard-limit-enabled') === 'true'
          && root.getAttribute('data-limit-disabled') !== 'true'
          && balance <= -parseIntAttr(root, 'data-hard-limit', 0);
        submit.disabled = limited;
      }
    }
  }

  // ---------------------------------------------------------------- misc actions

  function applyStatsPreset(button) {
    function pad(n) { return String(n).padStart(2, '0'); }
    function dateStr(d) { return d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate()); }

    var now = new Date();
    var tomorrow = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
    var from;
    switch (button.getAttribute('data-stats-preset')) {
      case 'week': from = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 7); break;
      case 'month': from = new Date(now.getFullYear(), now.getMonth() - 1, now.getDate()); break;
      default: from = new Date(now.getFullYear(), now.getMonth(), now.getDate());
    }

    var fromInput = $('input[name="from"]');
    var toInput = $('input[name="to"]');
    if (fromInput) fromInput.value = dateStr(from);
    if (toInput) toInput.value = dateStr(tomorrow);

    $all('[data-stats-preset]').forEach(function (b) { b.classList.remove('btn-active'); });
    button.classList.add('btn-active');

    var form = $('#stats-filter-form');
    if (form && window.htmx) window.htmx.trigger(form, 'submit');
  }

  function syncBatchSteps() {
    var marker = $('#menu-batch-content [data-batch-step]');
    var steps = doc.getElementById('menu-batch-steps');
    if (!marker || !steps) return;
    var reached = parseInt(marker.getAttribute('data-batch-step'), 10) || 0;
    $all('.step', steps).forEach(function (li, index) {
      li.classList.toggle('step-primary', index < reached);
    });
  }
  doc.addEventListener('htmx:afterSwap', syncBatchSteps);

  function exportProfile(button) {
    button.disabled = true;
    fetch(button.getAttribute('data-export-url'), {
      method: 'POST',
      headers: { 'X-CSRF-Token': csrfToken() },
      credentials: 'same-origin'
    }).then(function (response) {
      if (!response.ok) throw new Error('HTTP ' + response.status);
      return response.blob();
    }).then(function (blob) {
      var url = window.URL.createObjectURL(blob);
      var a = doc.createElement('a');
      a.href = url;
      a.download = button.getAttribute('data-export-filename') || 'export.zip';
      doc.body.appendChild(a);
      a.click();
      a.remove();
      window.URL.revokeObjectURL(url);
    }).catch(function () {
      showToast('error', 'Der Export ist fehlgeschlagen. Bitte erneut versuchen.');
    }).then(function () {
      button.disabled = false;
    });
  }

  function filterCards(input) {
    var query = input.value.trim().toLowerCase();
    $all(input.getAttribute('data-filter-input')).forEach(function (card) {
      var name = (card.getAttribute('data-name') || '').toLowerCase();
      card.style.display = name.indexOf(query) !== -1 ? '' : 'none';
    });
  }

  // ---------------------------------------------------------------- delegated events

  doc.addEventListener('click', function (evt) {
    var target = evt.target;
    if (!(target instanceof Element)) return;
    var el;

    if ((el = target.closest('[data-prevent-toggle]'))) {
      // Toggles open a confirm dialog; the server decides the new state.
      evt.preventDefault();
    }
    if ((el = target.closest('[data-close-modal]'))) {
      var dialog = el.closest('dialog');
      if (dialog) dialog.close();
      return;
    }
    if ((el = target.closest('[data-qty-step]'))) {
      var root = el.closest('[data-qty-root]');
      if (root) changeQty(root, parseInt(el.getAttribute('data-qty-step'), 10) || 0);
      return;
    }
    if ((el = target.closest('[data-action]'))) {
      switch (el.getAttribute('data-action')) {
        case 'toggle-theme': toggleTheme(); break;
        case 'export-profile': exportProfile(el); break;
        case 'batch-export':
          var select = $(el.getAttribute('data-export-select'));
          window.location.href = el.getAttribute('data-export-url') + '?category=' + encodeURIComponent(select ? select.value : 'all');
          break;
      }
      return;
    }
    if ((el = target.closest('[data-stats-preset]'))) {
      applyStatsPreset(el);
    }
  });

  doc.addEventListener('change', function (evt) {
    var target = evt.target;
    if (target instanceof Element && target.matches('[data-qty-input]')) {
      var root = target.closest('[data-qty-root]');
      if (root) changeQty(root, 0);
    }
  });

  doc.addEventListener('input', function (evt) {
    var target = evt.target;
    if (target instanceof Element && target.matches('[data-filter-input]')) filterCards(target);
  });

  // Elements that act like buttons (clickable list rows) work with the keyboard.
  doc.addEventListener('keydown', function (evt) {
    var target = evt.target;
    if (!(target instanceof Element) || !target.matches('[data-activate]')) return;
    if (evt.key === 'Enter' || evt.key === ' ') {
      evt.preventDefault();
      target.click();
    }
  });

  // ---------------------------------------------------------------- kiosk idle redirect

  function initIdleRedirect() {
    var url = doc.body.getAttribute('data-idle-redirect');
    if (!url) return;
    var delay = parseInt(doc.body.getAttribute('data-idle-timeout'), 10) || 60000;
    var timer = null;
    function reset() {
      clearTimeout(timer);
      if (window.location.pathname !== url) {
        timer = setTimeout(function () { window.location.href = url; }, delay);
      }
    }
    ['touchstart', 'click', 'keydown', 'scroll'].forEach(function (name) {
      doc.addEventListener(name, reset, { capture: true, passive: true });
    });
    reset();
  }

  // --- member/kiosk features ---

  // Menu search: filters items by name inside the root given by data-menu-search.
  // Items carry data-item-name, sections data-menu-section (hidden when all of
  // their items are), and data-menu-empty is shown when nothing matches.
  function applyMenuSearch(input) {
    var root = $(input.getAttribute('data-menu-search'));
    if (!root) return;
    var query = input.value.trim().toLowerCase();
    var anyVisible = false;
    $all('[data-item-name]', root).forEach(function (item) {
      var match = (item.getAttribute('data-item-name') || '').toLowerCase().indexOf(query) !== -1;
      item.hidden = !match;
    });
    $all('[data-menu-section]', root).forEach(function (section) {
      var visible = $all('[data-item-name]', section).some(function (item) { return !item.hidden; });
      section.hidden = !visible;
    });
    anyVisible = $all('[data-item-name]', root).some(function (item) { return !item.hidden; });
    var empty = $('[data-menu-empty]', root);
    if (empty) empty.classList.toggle('hidden', anyVisible || query === '');
  }

  doc.addEventListener('input', function (evt) {
    var target = evt.target;
    if (target instanceof Element && target.matches('[data-menu-search]')) applyMenuSearch(target);
  });

  // Re-apply an active search after rows were swapped in (e.g. favourites row).
  doc.addEventListener('htmx:afterSwap', function () {
    $all('[data-menu-search]').forEach(function (input) {
      if (input.value.trim() !== '') applyMenuSearch(input);
    });
  });

  // Keep every star button of an item in sync after a toggle (the item can
  // appear in favourites, recent and its category at once).
  doc.addEventListener('deckel:favoritesChanged', function (evt) {
    var detail = evt.detail || {};
    if (detail.item === undefined) return;
    var fav = detail.favorite === true;
    $all('[data-fav-item="' + String(detail.item).replace(/[^0-9]/g, '') + '"]').forEach(function (btn) {
      btn.setAttribute('aria-pressed', String(fav));
      btn.classList.toggle('text-warning', fav);
      btn.classList.toggle('text-base-content/50', !fav);
      var glyph = $('[data-fav-glyph]', btn);
      if (glyph) glyph.textContent = fav ? '\u2605' : '\u2606';
    });
  });

  // Kiosk PIN keypad: touch buttons fill a read-only password input.
  doc.addEventListener('click', function (evt) {
    var target = evt.target;
    if (!(target instanceof Element)) return;
    var el = target.closest('[data-pin-key], [data-pin-back], [data-pin-clear]');
    if (!el) return;
    var root = el.closest('[data-pin-root]');
    var input = root && $('[data-pin-input]', root);
    if (!input) return;
    if (el.hasAttribute('data-pin-key')) {
      if (input.value.length < 6) input.value += el.getAttribute('data-pin-key');
    } else if (el.hasAttribute('data-pin-back')) {
      input.value = input.value.slice(0, -1);
    } else {
      input.value = '';
    }
  });

  // A rejected PIN is cleared so the next attempt starts empty.
  doc.addEventListener('htmx:afterRequest', function (evt) {
    var elt = evt.detail && evt.detail.elt;
    if (!elt || !elt.querySelector || evt.detail.successful) return;
    var input = elt.querySelector('[data-pin-input]');
    if (input) input.value = '';
  });

  // --- end member/kiosk features ---

  // Admin nav links: mark the link for the current page (or a sub page such
  // as /admin/users/7/transactions) since admin pages carry no ActivePage.
  function markNavPath() {
    var here = window.location.pathname;
    $all('a[data-nav-path]').forEach(function (a) {
      var target = a.getAttribute('href');
      if (here === target || here.indexOf(target + '/') === 0) {
        a.classList.add('menu-active');
        a.setAttribute('aria-current', 'page');
      }
    });
  }

  // ---------------------------------------------------------------- init

  function init() {
    markNavPath();
    syncThemeButton();
    observeToasts();
    initIdleRedirect();
    syncBatchSteps();
    if ('serviceWorker' in navigator) {
      navigator.serviceWorker.register('/sw.js').catch(function () { /* optional */ });
    }
  }

  if (doc.readyState === 'loading') {
    doc.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();

// --- admin features ---
(function () {
  'use strict';

  // Quick-amount buttons ([data-quick-amount="10"] [data-quick-target="#input"])
  // fill the target amount input with "10,00".
  document.addEventListener('click', function (evt) {
    var target = evt.target;
    if (!(target instanceof Element)) return;
    var button = target.closest('[data-quick-amount]');
    if (!button) return;
    var input = document.querySelector(button.getAttribute('data-quick-target') || '');
    var euros = parseInt(button.getAttribute('data-quick-amount'), 10);
    if (!(input instanceof HTMLInputElement) || isNaN(euros)) return;
    input.value = euros + ',00';
    input.dispatchEvent(new Event('input', { bubbles: true }));
    input.dispatchEvent(new Event('change', { bubbles: true }));
    input.focus();
  });
})();
// --- end admin features ---
