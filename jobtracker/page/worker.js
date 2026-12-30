// Shows job alerts when the browser is woken for one. It holds nothing and
// never touches the page's own requests.
self.addEventListener('push', function(event) {
	event.waitUntil(self.registration.pushManager.getSubscription().then(function(subscription) {
		return fetch('/api/alerts/latest', {
			method: 'POST', credentials: 'omit',
			headers: { 'Content-Type': 'application/json' },
			body: JSON.stringify({ address: subscription.endpoint })
		});
	}).then(function(reply) {
		if (reply.ok) return reply.json();
		// Nothing was sent here yet: this is the test message.
		if (reply.status === 404) return { title: 'Job alerts are on', text: 'New jobs that match your alerts will show up here.' };
		throw new Error('unavailable');
	}).catch(function() {
		return { title: 'New jobs match your alerts', text: 'Open SalarySleuth to see them.' };
	}).then(function(latest) {
		return self.registration.showNotification(latest.title, {
			body: latest.text,
			tag: 'new-jobs',
			data: /^\/(#|$)/.test(latest.link) ? latest.link : '/'
		});
	}));
});

self.addEventListener('notificationclick', function(event) {
	event.notification.close();
	event.waitUntil(self.clients.openWindow(event.notification.data || '/'));
});
