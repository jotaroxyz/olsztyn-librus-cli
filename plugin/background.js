browser.action.onClicked.addListener(tab => {
  browser.tabs.create({url: browser.runtime.getURL("popup.html") + "?source=" + encodeURIComponent(tab.id)});
});
