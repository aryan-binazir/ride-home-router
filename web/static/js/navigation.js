(function () {
    const roster = document.querySelector('.roster-menu');
    const sheet = document.getElementById('nav-sheet');
    const narrow = window.matchMedia('(max-width: 820px)');

    document.addEventListener('click', event => {
        if (!roster.contains(event.target) || event.target.closest('a')) roster.open = false;

        // Calculation and route edits replace the results menu button.
        const button = event.target.closest('.results-menu');
        if (!button || !sheet || !narrow.matches) return;
        button.focus({preventScroll: true});
        sheet.showModal();
    });
    sheet?.addEventListener('click', event => {
        if (event.target === sheet) sheet.close();
    });
    narrow.addEventListener('change', () => {
        sheet?.close();
        roster.open = false;
    });
    document.addEventListener('keydown', event => {
        if (event.key === 'Escape' && roster.open) {
            roster.open = false;
            roster.querySelector('summary').focus();
        }
    });
    document.addEventListener('focusin', event => {
        if (!roster.contains(event.target)) roster.open = false;
    });
})();
