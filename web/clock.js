// Clock
// Sets the clock of the radio from the clock of this computer

const Clock = {
    initialized: false,
    timer: null,
    ahead: null, // ms, how far the radio is ahead of this computer

    init() {
        if (!this.initialized) {
            document.getElementById('clock-set-btn').addEventListener('click', () => this.set());
            this.initialized = true;
        }
        this.check();
        if (!this.timer) {
            this.timer = setInterval(() => this.show(), 500);
        }
    },

    // As a time server is asked: the answer was made in the middle of the way
    // there and back. The fastest of five is the best one
    async measure() {
        let best = null;
        for (let i = 0; i < 5; i++) {
            const start = performance.now();
            const t0 = Date.now();
            const response = await fetch('/api/clock', { cache: 'no-store' });
            const way = performance.now() - start;
            const data = await response.json();
            if (!data.success) {
                throw new Error(data.error);
            }
            if (!best || way < best.way) {
                best = { way, ahead: data.data.ms - (t0 + way / 2) };
            }
        }
        this.ahead = best.ahead;
    },

    async check() {
        try {
            await this.measure();
        } catch (error) {
            this.ahead = null;
        }
        this.show();
    },

    show() {
        const el = document.getElementById('clock-text');
        if (this.ahead === null) {
            el.textContent = 'Radio clock: unknown';
            return;
        }
        const s = this.ahead / 1000;
        const time = new Date(Date.now() + this.ahead).toLocaleString();
        const off = Math.abs(s) < 0.1 ? 'same as this computer'
            : Math.abs(s) < 120 ? `${Math.abs(s).toFixed(1)} s ${s > 0 ? 'ahead of' : 'behind'} this computer`
            : `wrong by ${Math.round(Math.abs(s) / 60)} min or more`;
        el.textContent = `Radio clock: ${time} (${off})`;
    },

    async set() {
        showLoading('Setting the clock...');
        try {
            await this.measure();
            const response = await fetch('/api/clock', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ ahead_ms: this.ahead })
            });
            const data = await response.json();
            if (data.success) {
                showToast('Clock set', 'success');
            } else {
                showToast(data.error || 'The clock was not set', 'error');
            }
        } catch (error) {
            showToast('The clock was not set', 'error');
        } finally {
            hideLoading();
        }
        this.check();
    }
};
