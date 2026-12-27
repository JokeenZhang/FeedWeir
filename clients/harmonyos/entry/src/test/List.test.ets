import accountDatabaseTest from './AccountDatabase.test';
import apiClientTest from './ApiClient.test';
import capabilitiesAndModelsTest from './CapabilitiesAndModels.test';
import locatorParserTest from './LocatorParser.test';
import serverProbeTest from './ServerProbe.test';
import syncEngineTest from './SyncEngine.test';

export default function testsuite(): void {
  serverProbeTest();
  capabilitiesAndModelsTest();
  locatorParserTest();
  syncEngineTest();
  apiClientTest();
  accountDatabaseTest();
}
