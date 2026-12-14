(function () {
    const roster = document.querySelector('.roster-menu');
    const sheet = document.getElementById('nav-sheet');
    const narrow = window.matchMedia('(max-width: 820px)');
    if (roster.querySelector('.active')) {
        document.querySelector('.roster-tab-button').setAttribute('aria-current', 'true');
    }

    document.addEventListener('click', event => {
        if (!roster.contains(event.target)) roster.open = false;

        // Calculation and route edits replace the results menu button.
        const button = event.target.closest('[aria-controls="nav-sheet"]');
        if (!button || !narrow.matches) return;
        const menu = button.classList.contains('results-menu');
        sheet.classList.toggle('show-pages', menu);
        document.getElementById('nav-sheet-title').textContent = menu ? 'Menu' : 'Roster';
        button.focus({preventScroll: true});
        sheet.showModal();
    });
    sheet.addEventListener('click', event => {
        if (event.target === sheet) sheet.close();
    });
    narrow.addEventListener('change', () => {
        sheet.close();
        roster.open = false;
    });
    document.addEventListener('keydown', event => {
        if (event.key === 'Escape' && roster.open) {
            roster.open = false;
            roster.querySelector('summary').focus();
        }
    });
    roster.addEventListener('focusout', event => {
        if (!roster.contains(event.relatedTarget)) roster.open = false;
    });
})();
