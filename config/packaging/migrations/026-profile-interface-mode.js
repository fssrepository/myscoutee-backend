// MongoDB's null equality also matches profiles created before this field existed.
// The filter is rechecked at write time so a concurrent explicit choice wins.
const result = db.users.updateMany({ interfaceMode: null }, { $set: { interfaceMode: 'lite' } });
print('Migration026: initialized the interface mode for ' + result.modifiedCount + ' profiles.');
