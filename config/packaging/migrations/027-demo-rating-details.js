// Only unchanged sample votes are eligible. Never infer personal criteria from a real vote.
if (db.getName() === 'demo_db' || db.getName() === 'e2e_db') {
    const samples = EJSON.parse(require('fs').readFileSync(
        process.env.MYSCOUTEE_MIGRATION_SEED_DIRECTORY + '/userRates.json', 'utf8'));
    if (samples.length !== 2759 || samples.some(row => !row._id || !row.syncKey || !row.ratingSnapshots)) {
        throw new Error('Expected the pinned demo rating details.');
    }
    const writes = [];
    for (const { ratingSnapshots, bridgeUserId, ...vote } of samples) {
        const original = { ...vote, campaignId: null, aggregated: { $ne: true } };
        for (const [actor, snapshot] of Object.entries(ratingSnapshots)) {
            const field = 'ratingSnapshots.' + actor;
            writes.push({ updateOne: {
                filter: { ...original, [field]: { $exists: false } },
                update: { $set: { [field]: snapshot } }
            } });
        }
        if (bridgeUserId) writes.push({ updateOne: {
            filter: { ...original, socialContext: 'separated-friends', bridgeUserId: null },
            update: { $set: { bridgeUserId } }
        } });
    }
    const result = db.userRates.bulkWrite(writes, { ordered: true });
    print('Migration027 added ' + result.modifiedCount + ' missing demo rating details and connections.');
}
