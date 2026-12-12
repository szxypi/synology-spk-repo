Ext.ns('SYNO.SDS.SynoRootAuth');

Ext.define('SYNO.SDS.SynoRootAuth.Application', {
    extend: 'SYNO.SDS.AppInstance',
    appWindowName: 'SYNO.SDS.SynoRootAuth.Main',
    constructor: function () {
        this.callParent(arguments);
    }
});

Ext.define('SYNO.SDS.SynoRootAuth.Main', {
    extend: 'SYNO.SDS.AppWindow',
    appInstance: null,

    constructor: function (cfg) {
        this.appInstance = cfg.appInstance;

        var config = Ext.apply({
            resizable: true,
            maximizable: true,
            minimizable: true,
            width: 1180,
            height: 760,
            minWidth: 860,
            minHeight: 540,
            layout: 'fit',
            items: [
                new Ext.BoxComponent({
                    height: '100%',
                    html: '<iframe src="/webman/3rdparty/SynoRootAuth/index.cgi/" frameborder="0" marginheight="0" marginwidth="0" width="100%" height="100%" style="border:0;display:block;width:100%;height:100%;background:#f3f5f9;"></iframe>'
                })
            ]
        }, cfg);

        this.callParent([config]);
    }
});
