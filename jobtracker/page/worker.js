// Shows job alerts when the browser is woken for one. It holds nothing and
// never touches the page's own requests.
self.addEventListener('push', function(event) {
	event.waitUntil(fetch('/api/alerts/latest', { credentials: 'same-origin' }).then(function(reply) {
		return reply.ok ? reply.json() : {};
	}).catch(function() { return {}; }).then(function(latest) {
		var fresh = Date.now() - Date.parse(latest.at) < 48 * 3600 * 1000;
		return self.registration.showNotification(fresh ? latest.title : 'SalarySleuth job alerts', {
			body: fresh ? latest.text : 'New jobs that match your alerts will show up here.',
			tag: 'new-jobs',
			data: fresh && /^\/(#|$)/.test(latest.link) ? latest.link : '/'
		});
	}));
});

self.addEventListener('notificationclick', function(event) {
	event.notification.close();
	event.waitUntil(self.clients.openWindow(event.notification.data || '/'));
});
