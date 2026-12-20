// System update
// Uploads a package of linht-build (or only the image from it, or the root
// file system archive of an image build) and has the radio install it
// (linht-update). The radio reboots at the end.

const Update = {
    initialized: false,
    timer: null,
    uploading: false,
    watching: false,   // an update was started or is running: keep asking
    status: null,

    init() {
        if (!this.initialized) {
            document.getElementById('update-refresh-btn').addEventListener('click', () => this.refresh());
            document.getElementById('update-upload-btn').addEventListener('click', () => {
                document.getElementById('update-input').click();
            });
            document.getElementById('update-input').addEventListener('change', (e) => {
                if (e.target.files.length > 0) {
                    this.upload(e.target.files[0]);
                }
                e.target.value = '';
            });
            document.getElementById('update-delete-btn').addEventListener('click', () => this.remove());
            document.getElementById('update-install-btn').addEventListener('click', () => this.install());
            this.initialized = true;
        }
        this.refresh();
    },

    async refresh() {
        try {
            const response = await fetch('/api/update', { cache: 'no-store' });
            const data = await response.json();
            if (!data.success) {
                throw new Error(data.error);
            }
            this.status = data.data;
            this.show();
        } catch (error) {
            // while it reboots the radio does not answer
            const el = document.getElementById('update-state');
            el.textContent = this.watching
                ? 'The radio does not answer: it is rebooting. This page finds it again.'
                : 'The radio does not answer';
            el.className = 'update-state update-state-running';
        }
        this.schedule();
    },

    // ask again while an update runs, and after it until the radio is back
    schedule() {
        clearTimeout(this.timer);
        const tabOpen = !document.getElementById('update-tab').classList.contains('hidden');
        if (this.watching && tabOpen) {
            this.timer = setTimeout(() => this.refresh(), 2000);
        }
    },

    show() {
        const st = this.status;
        const running = st.state === 'running';
        document.getElementById('update-version').textContent =
            st.slot ? `${st.version} (slot ${st.slot})` : st.version;

        const state = document.getElementById('update-state');
        state.className = 'update-state';
        if (running) {
            this.watching = true;
            state.textContent = `Installing: ${st.message}`;
            state.classList.add('update-state-running');
        } else if (st.state === 'failed') {
            this.watching = false;
            state.textContent = `The last update failed: ${st.message}`;
            state.classList.add('update-state-failed');
        } else if (st.state === 'done') {
            // "done" is written before the reboot: the radio answers for a
            // moment more, then is away, then is back with the new version
            state.textContent = this.watching
                ? 'The update is installed, the radio reboots'
                : 'The last update was installed';
            state.classList.add('update-state-done');
        } else if (!st.data_partition) {
            state.textContent = 'This system has no data partition on /home: it cannot be updated from here, flash a current image first';
            state.classList.add('update-state-failed');
        } else if (!st.slot) {
            state.textContent = 'This system has no slots A and B: it cannot be updated from here, flash a current image first';
            state.classList.add('update-state-failed');
        } else {
            state.textContent = '';
        }

        const file = document.getElementById('update-file');
        if (st.archive) {
            const when = new Date(st.archive.modified).toLocaleString();
            file.textContent = `${st.archive.name} (${formatBytes(st.archive.size)}, uploaded ${when})`;
        } else {
            file.textContent = `No archive uploaded (${formatBytes(st.free_bytes)} free)`;
        }

        const busy = running || this.uploading;
        document.getElementById('update-upload-btn').disabled = busy;
        document.getElementById('update-delete-btn').disabled = busy || !st.archive;
        document.getElementById('update-install-btn').disabled = busy || !st.archive || !st.data_partition || !st.slot;

        const log = document.getElementById('update-log');
        const atEnd = log.scrollHeight - log.scrollTop - log.clientHeight < 40;
        log.textContent = st.log || '';
        if (atEnd) {
            log.scrollTop = log.scrollHeight;
        }
    },

    // XMLHttpRequest, not fetch: it reports how much of the file is sent
    upload(file) {
        if (!['.tar.gz', '.wic.zst', '.tar.zst'].some(suffix => file.name.endsWith(suffix))) {
            showToast('Choose a LinHT package (.tar.gz) or the .wic.zst image from it', 'error');
            return;
        }
        const progress = document.getElementById('update-progress');
        const state = document.getElementById('update-state');
        const xhr = new XMLHttpRequest();

        const finish = (message, ok) => {
            this.uploading = false;
            progress.classList.add('hidden');
            showToast(message, ok ? 'success' : 'error');
            this.refresh();
        };

        xhr.upload.addEventListener('progress', (e) => {
            if (e.lengthComputable) {
                progress.value = e.loaded / e.total * 100;
                state.textContent = `Uploading: ${formatBytes(e.loaded)} of ${formatBytes(e.total)}`;
            }
        });
        xhr.addEventListener('load', () => {
            let data = {};
            try {
                data = JSON.parse(xhr.responseText);
            } catch (error) {
                // not JSON: the status code decides
            }
            if (xhr.status === 200 && data.success) {
                finish('Archive uploaded', true);
            } else {
                finish(data.error || `The upload failed (${xhr.status})`, false);
            }
        });
        xhr.addEventListener('error', () => finish('The upload failed', false));
        xhr.addEventListener('abort', () => finish('The upload was stopped', false));

        this.uploading = true;
        progress.value = 0;
        progress.classList.remove('hidden');
        state.className = 'update-state update-state-running';
        state.textContent = 'Uploading...';
        if (this.status) {
            this.show();
            state.textContent = 'Uploading...';
        }
        xhr.open('PUT', `/api/update/upload?name=${encodeURIComponent(file.name)}`);
        xhr.setRequestHeader('Content-Type', 'application/octet-stream');
        xhr.send(file);
    },

    async remove() {
        await apiCall('Deleting the archive...', '/api/update/file', { method: 'DELETE' }, 'Archive deleted');
        this.refresh();
    },

    async install() {
        const name = this.status && this.status.archive ? this.status.archive.name : 'the archive';
        const other = this.status && this.status.slot === 'A' ? 'B' : 'A';
        if (!confirm(`Install ${name}?\n\nIt is written into slot ${other}, then the radio reboots into it. /home is kept.`)) {
            return;
        }
        const data = await apiCall('Starting the update...', '/api/update/install', { method: 'POST' }, 'Update started');
        if (data) {
            this.watching = true;
        }
        this.refresh();
    }
};
